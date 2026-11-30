package clash

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestFlagValue(t *testing.T) {
	for _, tc := range []struct {
		line, name, want string
	}{
		{"/bin/verge-mihomo -d /cfg -ext-ctl-unix /tmp/verge.sock -secret abc", "-ext-ctl-unix", "/tmp/verge.sock"},
		{"/bin/verge-mihomo -d /cfg -ext-ctl-unix /tmp/verge.sock -secret abc", "-ext-ctl", ""},
		{"/bin/verge-mihomo -d /cfg -ext-ctl-unix /tmp/verge.sock -secret abc", "-secret", "abc"},
		{"/bin/mihomo -ext-ctl=127.0.0.1:9090 -secret=abc", "-ext-ctl", "127.0.0.1:9090"},
		{"/bin/mihomo -ext-ctl=127.0.0.1:9090 -secret=abc", "-secret", "abc"},
		{`/bin/mihomo -ext-ctl-unix="/tmp/a b.sock"`, "-ext-ctl-unix", "/tmp/a b.sock"},
		{"/bin/mihomo -ext-ctl-unix=/tmp/a.sock", "-ext-ctl", ""},
		{"/bin/mihomo -d /cfg", "-ext-ctl", ""},
	} {
		if got := flagValue(tc.line, tc.name); got != tc.want {
			t.Errorf("flagValue(%q, %q) = %q, want %q", tc.line, tc.name, got, tc.want)
		}
	}
}

func fakeCore(t *testing.T, version string, snap func(call int32) Snapshot) Endpoint {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/version":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": version, "meta": true})
		case "/connections":
			n := calls.Add(1)
			_ = json.NewEncoder(w).Encode(snap(n))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return Endpoint{Kind: KindHTTP, Address: srv.URL, Source: "test"}
}

func TestDetectPrefersActiveCore(t *testing.T) {
	orig := detectSampleDelay
	detectSampleDelay = 5 * time.Millisecond
	t.Cleanup(func() { detectSampleDelay = orig })

	// Core 1 sits earlier in priority with large historical traffic, but is idle now.
	idle := fakeCore(t, "v1.19.1", func(int32) Snapshot {
		return Snapshot{UploadTotal: 100000, DownloadTotal: 900000}
	})
	// Core 2 sits later in priority, carries live traffic delta.
	active := fakeCore(t, "v1.19.2", func(call int32) Snapshot {
		return Snapshot{
			UploadTotal:   int64(call) * 100,
			DownloadTotal: int64(call) * 500,
			Connections:   []Conn{{ID: "c1"}},
		}
	})
	ep, v, err := detectFrom(context.Background(), []Endpoint{idle, active})
	if err != nil {
		t.Fatal(err)
	}
	if ep.Address != active.Address || v != "v1.19.2" {
		t.Fatalf("got %s (%s), want active core %s", ep.Address, v, active.Address)
	}
}

func TestDetectPrefersOpenConnectionsWhenQuiet(t *testing.T) {
	orig := detectSampleDelay
	detectSampleDelay = 5 * time.Millisecond
	t.Cleanup(func() { detectSampleDelay = orig })

	idle := fakeCore(t, "v1.19.1", func(int32) Snapshot {
		return Snapshot{UploadTotal: 500000, DownloadTotal: 500000}
	})
	busy := fakeCore(t, "v1.19.1", func(int32) Snapshot {
		return Snapshot{
			UploadTotal:   1000,
			DownloadTotal: 2000,
			Connections:   []Conn{{ID: "b1"}, {ID: "b2"}},
		}
	})
	ep, _, err := detectFrom(context.Background(), []Endpoint{idle, busy})
	if err != nil {
		t.Fatal(err)
	}
	if ep.Address != busy.Address {
		t.Fatalf("got %s, want core with open connections %s", ep.Address, busy.Address)
	}
}

func TestDetectDeduplicatesSameCoreByPriority(t *testing.T) {
	orig := detectSampleDelay
	detectSampleDelay = 5 * time.Millisecond
	t.Cleanup(func() { detectSampleDelay = orig })

	// Two endpoints talking to the same core share open connection IDs: the
	// earlier endpoint in priority order must win even if the second reads slightly more bytes.
	first := fakeCore(t, "v1.19.1", func(int32) Snapshot {
		return Snapshot{UploadTotal: 100, DownloadTotal: 200, Connections: []Conn{{ID: "shared-uuid"}}}
	})
	second := fakeCore(t, "v1.19.1", func(int32) Snapshot {
		return Snapshot{UploadTotal: 150, DownloadTotal: 300, Connections: []Conn{{ID: "shared-uuid"}}}
	})
	ep, _, err := detectFrom(context.Background(), []Endpoint{first, second})
	if err != nil {
		t.Fatal(err)
	}
	if ep.Address != first.Address {
		t.Fatalf("got %s, want higher-priority endpoint %s for same core", ep.Address, first.Address)
	}
}

func TestProbeEndpoints(t *testing.T) {
	alive := fakeCore(t, "v1.19.9", func(int32) Snapshot {
		return Snapshot{UploadTotal: 10, DownloadTotal: 20, Connections: []Conn{{ID: "x"}, {ID: "y"}}}
	})
	dead := Endpoint{Kind: KindHTTP, Address: "http://127.0.0.1:1", Source: "default"}
	got := probeEndpoints(context.Background(), []Endpoint{alive, dead})
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if !got[0].Reachable || got[0].Version != "v1.19.9" || got[0].Conns != 2 || got[0].DownTotal != 20 || got[0].Endpoint != alive.String() {
		t.Fatalf("alive candidate = %+v", got[0])
	}
	if got[1].Reachable || got[1].Error == "" {
		t.Fatalf("dead candidate = %+v", got[1])
	}
}
