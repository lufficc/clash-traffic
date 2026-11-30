import { afterEach, beforeEach, describe, expect, setSystemTime, test } from "bun:test";
import { MAX_RANGE_DAYS, calculatorBase, defaultRange, loadRange, manualDateBounds, rangeByDays, resolve, saveRange } from "../src/lib/range";

describe("remembered time filters", () => {
  const original = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
  let items: Map<string, string>;

  beforeEach(() => {
    setSystemTime(new Date(2026, 0, 15, 12));
    items = new Map();
    Object.defineProperty(globalThis, "localStorage", {
      configurable: true,
      value: { getItem: (key: string) => items.get(key) ?? null, setItem: (key: string, value: string) => items.set(key, value) },
    });
  });
  afterEach(() => {
    setSystemTime();
    if (original) Object.defineProperty(globalThis, "localStorage", original);
    else Reflect.deleteProperty(globalThis, "localStorage");
  });

  test("restores exact input order and both calculator preferences", () => {
    const saved = { ...defaultRange(), preset: "custom" as const, from: "2026-02-04", to: "2026-01-05", direction: "forward" as const, days: 31 };
    saveRange(saved);
    const restored = loadRange();
    expect(restored).toEqual(saved);
    expect(calculatorBase(restored, "forward")).toBe("2026-01-05");
    expect(calculatorBase(restored, "backward")).toBe("2026-02-04");
  });

  test("relative presets move with today and retain the separate manual dates", () => {
    const saved = { ...defaultRange(), preset: "month" as const };
    saveRange(saved);
    setSystemTime(new Date(2026, 1, 3, 12));
    expect(loadRange()).toEqual(saved);
    expect(resolve(loadRange())).toEqual({ from: new Date(2026, 1, 1).getTime(), to: new Date(2026, 1, 4).getTime(), live: true });
  });

  test("no storage, malformed JSON and non-object records use the defaults", () => {
    expect(loadRange()).toEqual(defaultRange());
    for (const raw of ["{", "null", "[]", "42", '"old"', "{}"]) {
      items.set("range", raw);
      expect(loadRange()).toEqual(defaultRange());
    }
  });

  test("older records retain valid fields; a missing or invalid custom pair falls back together", () => {
    const defaults = defaultRange();
    const old = { preset: "custom", from: "2024-02-29", to: "2024-03-30" };
    items.set("range", JSON.stringify(old));
    expect(loadRange()).toEqual({ ...defaults, ...old });
    for (const patch of [{ to: undefined }, { to: "2025-02-29" }, { from: null }, { to: "9800-12-31" }]) {
      items.set("range", JSON.stringify({ ...old, ...patch, days: 31 }));
      expect(loadRange()).toEqual({ ...defaults, days: 31 });
    }
    items.set("range", JSON.stringify({ preset: "7d", direction: "forward" }));
    expect(loadRange()).toEqual({ ...defaults, preset: "7d", direction: "forward" });
    for (const days of [0, 1.5, MAX_RANGE_DAYS + 1, "31"]) {
      items.set("range", JSON.stringify({ ...old, preset: "retired", direction: "other", days }));
      expect(loadRange()).toEqual({ ...defaults, from: old.from, to: old.to });
    }
  });

  test("a denied storage getter or a full store does not interrupt filtering", () => {
    const range = defaultRange();
    Object.defineProperty(globalThis, "localStorage", { configurable: true, get() { throw new Error("Access denied"); } });
    expect(loadRange()).toEqual(range);
    expect(() => saveRange(range)).not.toThrow();
    Object.defineProperty(globalThis, "localStorage", { configurable: true, value: { setItem() { throw new Error("Quota exceeded"); } } });
    expect(() => saveRange(range)).not.toThrow();
  });

  test("manual bounds allow either end of a future period to be restored up to the inclusive limit", () => {
    const base = "2030-01-31";
    for (const direction of ["backward", "forward"] as const) {
      const dates = rangeByDays(base, direction, MAX_RANGE_DAYS)!;
      expect(manualDateBounds(dates.from).max).toBe(dates.to);
      expect(manualDateBounds(dates.to).min).toBe(dates.from);
    }
    expect(manualDateBounds("1998-01-01")).toEqual({ min: "0001-01-01", max: "2026-01-15" });
    expect(manualDateBounds("9999-12-31").max).toBe("9999-12-31");
  });
});
