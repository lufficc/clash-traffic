import { describe, expect, setSystemTime, test } from "bun:test";
import { takeChanged } from "../src/lib/form";
import { setLang } from "../src/lib/i18n";
import { appendRate, newerLive } from "../src/lib/live";
import { MAX_RANGE_DAYS, rangeByDays, rangeLabel, resolve } from "../src/lib/range";
import type { Live } from "../src/mygo";

const live = (seq: number, n: number, run = "r1", t = seq): Live => ({ t, upRate: 0, downRate: 0, coreUp: 0, coreDown: 0, conns: [], total: n, run, seq });

describe("newerLive (review B10)", () => {
  test("a late reply does not replace a newer event", () => {
    const event = live(2000, 300);
    const lateReply = live(1000, 500);
    expect(newerLive(event, lateReply)).toBe(event);
  });
  test("a newer snapshot replaces an older one", () => {
    expect(newerLive(live(1000, 1), live(2000, 2)).seq).toBe(2000);
    expect(newerLive(null, live(5, 1)).seq).toBe(5);
  });
  test("the clock going back does not stop the page (review R8)", () => {
    const before = live(10, 1, "r1", 5_000_000);
    const after = live(11, 1, "r1", 1_000_000); // an hour earlier by the clock
    expect(newerLive(before, after)).toBe(after);
  });
  test("a snapshot of a new run replaces the old run's", () => {
    expect(newerLive(live(500, 1, "old"), live(1, 1, "new")).run).toBe("new");
  });
});

describe("custom range (review #18)", () => {
  test("both days count, in either order", () => {
    for (const [from, to] of [
      ["2026-10-12", "2026-10-14"],
      ["2026-10-14", "2026-10-12"],
    ]) {
      const r = { preset: "custom" as const, from: from!, to: to! };
      const { from: a, to: b } = resolve(r);
      expect(new Date(a).getDate()).toBe(12);
      expect((b - a) / 86_400_000).toBe(3);
      setLang("zh-Hans");
      expect(rangeLabel(r)).toBe("2026-10-12 至 2026-10-14");
      setLang("en");
      expect(rangeLabel(r)).toBe("2026-10-12 to 2026-10-14");
    }
  });
});

describe("custom range by day count", () => {
  test("both billing examples count the base date as day one", () => {
    expect(rangeByDays("2026-01-31", "backward", 30)).toEqual({ from: "2026-01-02", to: "2026-01-31" });
    expect(rangeByDays("2026-01-01", "forward", 30)).toEqual({ from: "2026-01-01", to: "2026-01-30" });
    for (const direction of ["backward", "forward"] as const) {
      expect(rangeByDays("2026-01-01", direction, 1)).toEqual({ from: "2026-01-01", to: "2026-01-01" });
    }
  });

  test("crosses leap days, year ends and daylight-saving changes by calendar date", () => {
    expect(rangeByDays("2024-03-01", "backward", 3)?.from).toBe("2024-02-28");
    expect(rangeByDays("2025-12-31", "forward", 2)?.to).toBe("2026-01-01");
    for (const [month, last] of [[3, 9], [11, 2]] as const) {
      const end = `2026-${String(month).padStart(2, "0")}-${String(last).padStart(2, "0")}`;
      const dates = rangeByDays(end, "backward", 3)!;
      const bounds = resolve({ preset: "custom", ...dates });
      expect(bounds.from).toBe(new Date(2026, month - 1, last - 2).getTime());
      expect(bounds.to).toBe(new Date(2026, month - 1, last + 1).getTime());
    }
  });

  test("rejects empty or impossible dates, invalid counts and unrepresentable ends", () => {
    for (const base of ["", "2025-02-29", "2026-13-01", "2026-1-1", "0000-01-01"]) {
      expect(rangeByDays(base, "forward", 1)).toBeNull();
    }
    for (const n of [NaN, Infinity, -1, 0, 1.5, MAX_RANGE_DAYS + 1]) {
      expect(rangeByDays("2026-01-01", "backward", n)).toBeNull();
    }
    expect(rangeByDays("2026-01-01", "forward", MAX_RANGE_DAYS)).not.toBeNull();
    expect(rangeByDays("0001-01-01", "backward", 2)).toBeNull();
    expect(rangeByDays("9999-12-31", "forward", 2)).toBeNull();
    expect(rangeByDays("0100-01-01", "backward", 2)?.from).toBe("0099-12-31");
  });

  test("keeps future endpoints, refreshing only periods that include today", () => {
    setSystemTime(new Date(2026, 0, 15, 12));
    try {
      for (const [anchor, days, live] of [["2026-01-31", 30, true], ["2026-01-31", 2, false], ["2026-01-14", 2, false]] as const) {
        const dates = rangeByDays(anchor, "backward", days)!;
        expect(dates.to).toBe(anchor);
        expect(resolve({ preset: "custom", ...dates }).live).toBe(live);
      }
    } finally {
      setSystemTime();
    }
  });
});

describe("appendRate (round four, B4)", () => {
  const empty = { rates: [], run: "", seq: 0 };
  test("each snapshot once, in order", () => {
    let st = appendRate(empty, live(1, 0, "r", 1000));
    st = appendRate(st, live(2, 0, "r", 2000));
    st = appendRate(st, live(2, 0, "r", 2000)); // again
    st = appendRate(st, live(1, 0, "r", 1000)); // late
    expect(st.rates.map((p) => p.t)).toEqual([1000, 2000]);
  });
  test("the clock going back starts the chart over", () => {
    let st = appendRate(empty, live(1, 0, "r", 5_000_000));
    st = appendRate(st, live(2, 0, "r", 5_001_000));
    st = appendRate(st, live(3, 0, "r", 1_000_000)); // an hour earlier
    st = appendRate(st, live(4, 0, "r", 1_001_000));
    expect(st.rates.map((p) => p.t)).toEqual([1_000_000, 1_001_000]);
  });
  test("keeps the last points only", () => {
    let st = empty as ReturnType<typeof appendRate>;
    for (let i = 1; i <= 10; i++) st = appendRate(st, live(i, 0, "r", i * 1000), 4);
    expect(st.rates.length).toBe(4);
    expect(st.rates[0]!.t).toBe(7000);
  });
});

describe("takeChanged (review 7, P2-3)", () => {
  const saved = { autoCheckUpdates: true, autoInstallUpdates: false, deviceName: "Mac" };
  test("an unsaved edit outlives a check for updates", () => {
    const form = { ...saved, autoInstallUpdates: true, deviceName: "MacBook" };
    // A check sends the preferences as they are, unchanged.
    expect(takeChanged(form, saved, { autoCheckUpdates: true, autoInstallUpdates: false })).toEqual(form);
  });
  test("a change from the update window shows in fields left alone", () => {
    const form = { ...saved, deviceName: "MacBook" };
    expect(takeChanged(form, saved, { autoCheckUpdates: true, autoInstallUpdates: true })).toEqual({ ...form, autoInstallUpdates: true });
  });
  test("an edited field keeps the edit, the others follow", () => {
    const form = { ...saved, autoCheckUpdates: false };
    expect(takeChanged(form, saved, { autoCheckUpdates: true, autoInstallUpdates: true })).toEqual({ ...form, autoInstallUpdates: true });
  });
});
