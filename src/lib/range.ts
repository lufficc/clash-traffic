import { isoDate } from "./format";
import { t } from "./i18n";
import { readPreference, writePreference } from "./storage";

export type Preset = "today" | "yesterday" | "7d" | "30d" | "month" | "custom";

/** The ranges, with their labels in English: t() shows them. */
export const PRESETS: { id: Preset; label: string }[] = [
  { id: "today", label: "Today" },
  { id: "yesterday", label: "Yesterday" },
  { id: "7d", label: "Last 7 days" },
  { id: "30d", label: "Last 30 days" },
  { id: "month", label: "This month" },
  { id: "custom", label: "Custom" },
];

export interface Range {
  preset: Preset;
  /** yyyy-mm-dd, for custom ranges, both days included */
  from: string;
  to: string;
}

function midnight(d = new Date()): Date {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate());
}

function addDays(d: Date, n: number): Date {
  const result = new Date(d);
  result.setDate(result.getDate() + n);
  result.setHours(0, 0, 0, 0);
  return result;
}

function parseDay(s: unknown): Date | null {
  if (typeof s !== "string" || !/^\d{4}-\d{2}-\d{2}$/.test(s)) return null;
  const day = new Date(`${s}T00:00:00`);
  return day.getFullYear() >= 1 && isoDate(day.getTime()) === s ? day : null;
}

// Reports build an hourly index for every day in the requested span.
export const MAX_RANGE_DAYS = 3660;
export type Direction = "backward" | "forward";

export interface RangePreferences extends Range {
  direction: Direction;
  days: number;
}

/** Valid day counts can be shared between the number input, calculator and saved preferences. */
export function validDayCount(value: unknown): value is number {
  return typeof value === "number" && Number.isInteger(value) && value >= 1 && value <= MAX_RANGE_DAYS;
}

function boundedDate(day: Date): string {
  if (day.getFullYear() < 1) return "0001-01-01";
  if (day.getFullYear() > 9999) return "9999-12-31";
  return isoDate(day.getTime());
}

/**
 * Either endpoint can move freely through historical dates. When a period
 * includes future dates, limit its hourly index to the same span as the
 * calculator. Only the opposite endpoint determines these picker bounds.
 */
export function manualDateBounds(other: string): { min: string; max: string } {
  const today = isoDate(Date.now());
  const day = parseDay(other) ?? midnight();
  const last = boundedDate(addDays(day, MAX_RANGE_DAYS - 1));
  return {
    min: other > today ? boundedDate(addDays(day, 1 - MAX_RANGE_DAYS)) : "0001-01-01",
    max: last > today ? last : today,
  };
}

/**
 * Count local calendar days with the base date as day one. Both endpoints
 * stay inclusive here; resolve() supplies the exclusive end for queries.
 * An incomplete draft or a result outside the date inputs' years has no range.
 */
export function rangeByDays(base: string, direction: Direction, days: number): Pick<Range, "from" | "to"> | null {
  const day = parseDay(base);
  if (!day || !validDayCount(days)) return null;
  const other = addDays(day, direction === "backward" ? 1 - days : days - 1);
  if (other.getFullYear() < 1 || other.getFullYear() > 9999) return null;
  const end = isoDate(other.getTime());
  return direction === "backward" ? { from: end, to: base } : { from: base, to: end };
}

/** The milliseconds a range covers, [from, to). */
export function resolve(r: Range): { from: number; to: number; live: boolean } {
  const today = midnight();
  const tomorrow = addDays(today, 1);
  switch (r.preset) {
    case "today":
      return { from: today.getTime(), to: tomorrow.getTime(), live: true };
    case "yesterday":
      return { from: addDays(today, -1).getTime(), to: today.getTime(), live: false };
    case "7d":
      return { from: addDays(today, -6).getTime(), to: tomorrow.getTime(), live: true };
    case "30d":
      return { from: addDays(today, -29).getTime(), to: tomorrow.getTime(), live: true };
    case "month":
      return { from: new Date(today.getFullYear(), today.getMonth(), 1).getTime(), to: tomorrow.getTime(), live: true };
    case "custom": {
      // Both days count, whichever order they were picked in.
      const [first, last] = ordered(r);
      const end = addDays(last, 1);
      return { from: first.getTime(), to: end.getTime(), live: first <= today && today < end };
    }
  }
}

function ordered(r: Range): [Date, Date] {
  const today = midnight();
  const a = parseDay(r.from) ?? today;
  const b = parseDay(r.to) ?? today;
  return a <= b ? [a, b] : [b, a];
}

/** Seed the calculator from the effective report dates, including reversed manual input. */
export function calculatorBase(r: Range, direction: Direction): string {
  const [first, last] = ordered(r);
  return isoDate((direction === "backward" ? last : first).getTime());
}

export function defaultRange(): RangePreferences {
  const today = isoDate(Date.now());
  return { preset: "today", from: isoDate(addDays(midnight(), -6).getTime()), to: today, direction: "backward", days: 30 };
}

/**
 * Restore independently usable preferences from older or incomplete records.
 * Custom endpoints form a pair: a broken pair falls back to the default
 * dates and, if custom was selected, to Today. Relative presets stay relative.
 */
export function loadRange(): RangePreferences {
  const range = defaultRange();
  const raw = readPreference("range");
  if (!raw) return range;
  let saved;
  try {
    saved = JSON.parse(raw);
  } catch {
    return range;
  }
  if (!saved || typeof saved !== "object" || Array.isArray(saved)) return range;
  range.preset = PRESETS.find((p) => p.id === saved.preset)?.id ?? range.preset;
  if (saved.direction === "forward" || saved.direction === "backward") range.direction = saved.direction;
  if (validDayCount(saved.days)) range.days = saved.days;
  if (parseDay(saved.from) && parseDay(saved.to)) {
    const { min, max } = manualDateBounds(saved.from);
    if (saved.to >= min && saved.to <= max) return { ...range, from: saved.from, to: saved.to };
  }
  if (range.preset === "custom") range.preset = "today";
  return range;
}

/** Save the selected preset and its custom inputs, never the resolved timestamps. */
export function saveRange(range: RangePreferences): void {
  writePreference("range", JSON.stringify(range));
}

export function rangeLabel(r: Range): string {
  if (r.preset === "custom") {
    const [a, b] = ordered(r);
    return t("{from} to {to}", { from: isoDate(a.getTime()), to: isoDate(b.getTime()) });
  }
  return t(PRESETS.find((p) => p.id === r.preset)?.label ?? "");
}
