package clash

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"clashtraffic/internal/i18n"
)

// Candidate is a controller address that automatic detection tries, with
// whether a core answered there when probed.
type Candidate struct {
	Endpoint  string `json:"endpoint"`
	Kind      Kind   `json:"kind"`
	Address   string `json:"address"`
	Source    string `json:"source"`
	Reachable bool   `json:"reachable"`
	Version   string `json:"version"`
	Conns     int    `json:"conns"`
	UpTotal   int64  `json:"upTotal"`
	DownTotal int64  `json:"downTotal"`
	Error     string `json:"error"`
}

// detectSampleDelay is how long Detect waits between two /connections reads
// when more than one distinct core answers, to prefer the one carrying traffic.
var detectSampleDelay = 300 * time.Millisecond

// Detect finds the controller of the running Clash core: it probes the
// controllers automatic detection finds, and when more than one distinct
// core answers, prefers the one carrying traffic over fixed config order.
func Detect(ctx context.Context) (Endpoint, string, error) {
	return detectFrom(ctx, Candidates())
}

// Probe checks every candidate automatic detection would try and reports
// which ones answer, with their version and current activity.
func Probe(ctx context.Context) []Candidate {
	return probeEndpoints(ctx, Candidates())
}

type probeResult struct {
	ep      Endpoint
	version string
	snap    *Snapshot
	err     error
}

func probeVersions(ctx context.Context, cands []Endpoint) []probeResult {
	res := make([]probeResult, len(cands))
	var wg sync.WaitGroup
	for i, ep := range cands {
		wg.Add(1)
		go func(i int, ep Endpoint) {
			defer wg.Done()
			c := NewClient(ep)
			defer c.Close()
			tctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			v, err := c.Version(tctx)
			cancel()
			res[i] = probeResult{ep: ep, version: v, err: err}
		}(i, ep)
	}
	wg.Wait()
	return res
}

func fetchSnapshots(ctx context.Context, eps []Endpoint) []*Snapshot {
	snaps := make([]*Snapshot, len(eps))
	var wg sync.WaitGroup
	for i, ep := range eps {
		wg.Add(1)
		go func(i int, ep Endpoint) {
			defer wg.Done()
			c := NewClient(ep)
			defer c.Close()
			tctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			s, err := c.Connections(tctx)
			cancel()
			if err == nil {
				snaps[i] = s
			}
		}(i, ep)
	}
	wg.Wait()
	return snaps
}

func probeEndpoints(ctx context.Context, cands []Endpoint) []Candidate {
	versions := probeVersions(ctx, cands)
	var aliveIdx []int
	var aliveEps []Endpoint
	for i, r := range versions {
		if r.err == nil {
			aliveIdx = append(aliveIdx, i)
			aliveEps = append(aliveEps, r.ep)
		}
	}
	snaps := fetchSnapshots(ctx, aliveEps)
	snapByIdx := make(map[int]*Snapshot, len(aliveIdx))
	for j, idx := range aliveIdx {
		snapByIdx[idx] = snaps[j]
	}
	out := make([]Candidate, len(cands))
	for i, r := range versions {
		c := Candidate{
			Endpoint: r.ep.String(),
			Kind:     r.ep.Kind,
			Address:  r.ep.Address,
			Source:   r.ep.Source,
		}
		if r.err != nil {
			c.Error = r.err.Error()
		} else {
			c.Reachable = true
			c.Version = r.version
			if s := snapByIdx[i]; s != nil {
				c.Conns = len(s.Connections)
				c.UpTotal = s.UploadTotal
				c.DownTotal = s.DownloadTotal
			}
		}
		out[i] = c
	}
	return out
}

func detectFrom(ctx context.Context, cands []Endpoint) (Endpoint, string, error) {
	if len(cands) == 0 {
		return Endpoint{}, "", errors.New(i18n.T("Clash Verge's controller was not found: make sure Clash Verge is running"))
	}
	versions := probeVersions(ctx, cands)
	var alive []probeResult
	var errs []string
	for _, r := range versions {
		if r.err == nil {
			alive = append(alive, r)
		} else {
			errs = append(errs, fmt.Sprintf("%s: %v", r.ep, r.err))
		}
	}
	if len(alive) == 0 {
		if ctx.Err() != nil {
			return Endpoint{}, "", ctx.Err()
		}
		return Endpoint{}, "", i18n.Errorf("cannot connect to the Clash controller (tried %d addresses): %s", len(cands), strings.Join(errs, "; "))
	}
	if len(alive) == 1 {
		return alive[0].ep, alive[0].version, nil
	}

	// Multiple controllers answered: fetch snapshots and deduplicate endpoints
	// that belong to the same core (e.g. Unix socket + HTTP on one mihomo).
	eps := make([]Endpoint, len(alive))
	for i, r := range alive {
		eps[i] = r.ep
	}
	snaps1 := fetchSnapshots(ctx, eps)
	for i := range alive {
		alive[i].snap = snaps1[i]
	}
	distinct := dedupCores(alive)
	if len(distinct) == 1 {
		return distinct[0].ep, distinct[0].version, nil
	}

	// Two or more distinct cores are running: sample briefly so the one
	// actually carrying traffic wins over an idle core sitting earlier in
	// the priority list.
	if detectSampleDelay > 0 {
		timer := time.NewTimer(detectSampleDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return Endpoint{}, "", ctx.Err()
		case <-timer.C:
		}
	}
	deps := make([]Endpoint, len(distinct))
	for i, r := range distinct {
		deps[i] = r.ep
	}
	snaps2 := fetchSnapshots(ctx, deps)

	type ranked struct {
		probeResult
		snap2 *Snapshot
		delta int64
		conns int
		total int64
	}
	var candidates []ranked
	for i, r := range distinct {
		s1, s2 := r.snap, snaps2[i]
		rk := ranked{probeResult: r, snap2: s2}
		if s1 != nil && s2 != nil {
			rk.delta = max(s2.UploadTotal-s1.UploadTotal, 0) + max(s2.DownloadTotal-s1.DownloadTotal, 0)
		}
		latest := s2
		if latest == nil {
			latest = s1
		}
		if latest != nil {
			rk.conns = len(latest.Connections)
			rk.total = latest.UploadTotal + latest.DownloadTotal
		}
		// Drop if snap2 reveals it is actually the same core as an earlier one.
		dup := false
		for _, prev := range candidates {
			if sameSnapshot(prev.version, prev.snap2, rk.version, rk.snap2) {
				dup = true
				break
			}
		}
		if !dup {
			candidates = append(candidates, rk)
		}
	}
	best := candidates[0]
	for _, rk := range candidates[1:] {
		if moreActive(rk.delta, rk.conns, rk.total, best.delta, best.conns, best.total) {
			best = rk
		}
	}
	return best.ep, best.version, nil
}

func dedupCores(alive []probeResult) []probeResult {
	var out []probeResult
	for _, r := range alive {
		dup := false
		for _, prev := range out {
			if sameSnapshot(prev.version, prev.snap, r.version, r.snap) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, r)
		}
	}
	return out
}

// sameSnapshot reports whether two endpoints appear to talk to the same core:
// they share an open connection ID, or both are idle with identical counters
// and version.
func sameSnapshot(vA string, a *Snapshot, vB string, b *Snapshot) bool {
	if a == nil || b == nil {
		return false
	}
	if len(a.Connections) > 0 && len(b.Connections) > 0 {
		ids := make(map[string]struct{}, len(a.Connections))
		for i := range a.Connections {
			ids[a.Connections[i].ID] = struct{}{}
		}
		for i := range b.Connections {
			if _, ok := ids[b.Connections[i].ID]; ok {
				return true
			}
		}
		return false
	}
	return len(a.Connections) == 0 && len(b.Connections) == 0 &&
		vA == vB && a.UploadTotal == b.UploadTotal && a.DownloadTotal == b.DownloadTotal
}

func moreActive(dA int64, cA int, tA int64, dB int64, cB int, tB int64) bool {
	if dA != dB {
		return dA > dB
	}
	if cA != cB {
		return cA > cB
	}
	return tA > tB
}

// Candidates lists the controllers to try, most likely first.
func Candidates() []Endpoint {
	var out []Endpoint
	seen := map[string]bool{}
	add := func(ep Endpoint) {
		if ep.Address == "" || seen[ep.String()] {
			return
		}
		if ep.Kind == KindUnix {
			if runtime.GOOS == "windows" {
				return
			}
			if _, err := os.Stat(ep.Address); err != nil {
				return
			}
		}
		if ep.Kind == KindPipe && runtime.GOOS != "windows" {
			return
		}
		seen[ep.String()] = true
		out = append(out, ep)
	}

	for _, ep := range fromProcesses() {
		add(ep)
	}
	var fileSecret string
	for _, ep := range fromConfigFiles() {
		if ep.Kind == KindHTTP && fileSecret == "" {
			fileSecret = ep.Secret
		}
		add(ep)
	}
	for _, ep := range fromFlClash() {
		if ep.Kind == KindHTTP && fileSecret == "" {
			fileSecret = ep.Secret
		}
		add(ep)
	}
	for _, ep := range fromRunningPipes() {
		add(ep)
	}
	switch runtime.GOOS {
	case "windows":
		add(Endpoint{Kind: KindPipe, Address: `\\.\pipe\verge-mihomo`, Source: "default"})
	default:
		add(Endpoint{Kind: KindUnix, Address: fmt.Sprintf("/var/run/clash-verge-service/users/%d/verge-mihomo.sock", os.Getuid()), Source: "default"})
		add(Endpoint{Kind: KindUnix, Address: "/tmp/verge/verge-mihomo.sock", Source: "default"})
		add(Endpoint{Kind: KindUnix, Address: filepath.Join(os.TempDir(), "verge-mihomo.sock"), Source: "default"})
		add(Endpoint{Kind: KindUnix, Address: "/tmp/verge-mihomo.sock", Source: "default"})
	}
	add(Endpoint{Kind: KindHTTP, Address: "http://127.0.0.1:9097", Secret: fileSecret, Source: "default"})
	add(Endpoint{Kind: KindHTTP, Address: "http://127.0.0.1:9090", Secret: fileSecret, Source: "default"})
	return out
}

// fromProcesses reads the controllers of running mihomo / clash cores off
// their command lines, as Clash Verge starts them with -ext-ctl-unix.
func fromProcesses() []Endpoint {
	if runtime.GOOS == "windows" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "axww", "-o", "command=").Output()
	if err != nil {
		return nil
	}
	var eps []Endpoint
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		low := strings.ToLower(line)
		if !strings.Contains(low, "mihomo") && !strings.Contains(low, "clash") {
			continue
		}
		secret := flagValue(line, "-secret")
		if v := flagValue(line, "-ext-ctl-unix"); v != "" {
			eps = append(eps, Endpoint{Kind: KindUnix, Address: v, Source: "the running core"})
		}
		if v := flagValue(line, "-ext-ctl"); v != "" {
			if ep, err := ParseEndpoint(v, secret); err == nil {
				ep.Source = "the running core"
				eps = append(eps, ep)
			}
		}
	}
	return eps
}

// flagValue returns the value after " name " or " name=" in a command
// line, up to the next flag.
func flagValue(line, name string) string {
	i := strings.Index(line, " "+name+" ")
	if i < 0 {
		i = strings.Index(line, " "+name+"=")
	}
	if i < 0 {
		return ""
	}
	v := line[i+len(name)+2:]
	if j := strings.Index(v, " -"); j >= 0 {
		v = v[:j]
	}
	return strings.Trim(strings.TrimSpace(v), `"'`)
}

// linuxDataHome returns the directory of applications' data on Linux.
func linuxDataHome() string {
	if data := os.Getenv("XDG_DATA_HOME"); data != "" {
		return data
	}
	if home, _ := os.UserHomeDir(); home != "" {
		return filepath.Join(home, ".local", "share")
	}
	return ""
}

// VergeDirs returns the data directories of Clash Verge Rev and Clash
// Verge that exist on this machine.
func VergeDirs() []string {
	home, _ := os.UserHomeDir()
	cfg, _ := os.UserConfigDir()
	ids := []string{"io.github.clash-verge-rev.clash-verge-rev", "io.github.clash-verge-rev.clash-verge-rev.dev"}
	var bases []string
	if cfg != "" {
		bases = append(bases, cfg)
	}
	if runtime.GOOS == "linux" {
		if data := linuxDataHome(); data != "" {
			bases = append(bases, data)
		}
	}
	var dirs []string
	for _, b := range bases {
		for _, id := range ids {
			dirs = append(dirs, filepath.Join(b, id))
		}
	}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".config", "clash-verge")) // the original Clash Verge
	}
	var found []string
	for _, d := range dirs {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			found = append(found, d)
		}
	}
	return found
}

// fromConfigFiles reads the controllers of Clash Verge's configuration:
// clash-verge.yaml, the runtime configuration it gives the core, then
// config.yaml, its base.
func fromConfigFiles() []Endpoint {
	var eps []Endpoint
	for _, dir := range VergeDirs() {
		for _, name := range []string{"clash-verge.yaml", "config.yaml"} {
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				continue
			}
			src := filepath.Base(dir) + "/" + name
			secret := yamlScalar(data, "secret")
			if v := yamlScalar(data, "external-controller-unix"); v != "" {
				eps = append(eps, Endpoint{Kind: KindUnix, Address: v, Source: src})
			}
			if v := yamlScalar(data, "external-controller-pipe"); v != "" {
				eps = append(eps, Endpoint{Kind: KindPipe, Address: v, Source: src})
			}
			if v := yamlScalar(data, "external-controller"); v != "" {
				if strings.HasPrefix(v, "0.0.0.0:") || strings.HasPrefix(v, ":") {
					v = "127.0.0.1:" + v[strings.LastIndex(v, ":")+1:]
				}
				if ep, err := ParseEndpoint(v, secret); err == nil {
					ep.Source = src
					eps = append(eps, ep)
				}
			}
		}
	}
	return eps
}

// yamlScalar returns the value of a top-level scalar key of a YAML
// document, which is all the controller settings are.
func yamlScalar(data []byte, key string) string {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	prefix := key + ":"
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		v := strings.TrimSpace(line[len(prefix):])
		switch {
		case strings.HasPrefix(v, `"`):
			if s, err := strconv.Unquote(v[:strings.LastIndex(v, `"`)+1]); err == nil {
				return s
			}
			return strings.Trim(v, `"`)
		case strings.HasPrefix(v, "'"):
			v = v[1:]
			if j := strings.LastIndex(v, "'"); j >= 0 {
				v = v[:j]
			}
			return strings.ReplaceAll(v, "''", "'")
		}
		if j := strings.Index(v, " #"); j >= 0 {
			v = strings.TrimSpace(v[:j])
		}
		if v == "~" || v == "null" {
			return ""
		}
		return v
	}
	return ""
}
