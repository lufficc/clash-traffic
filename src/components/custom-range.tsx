import { useState } from "preact/hooks";
import { isoDate } from "../lib/format";
import { t } from "../lib/i18n";
import { MAX_RANGE_DAYS, calculatorBase, manualDateBounds, rangeByDays, validDayCount, type Direction, type RangePreferences } from "../lib/range";

/** Remember valid calculator settings as they change. Only Apply replaces the report dates. */
export function CustomRange({ range, onChange }: { range: RangePreferences; onChange: (patch: Partial<RangePreferences>) => void }) {
  const [counting, setCounting] = useState(false);
  const [base, setBase] = useState("");
  const [days, setDays] = useState(String(range.days));

  if (!counting) {
    const edit = (key: "from" | "to", input: HTMLInputElement) => {
      if (!input.value && !input.validity.badInput) input.value = isoDate(Date.now());
      if (!input.validity.valid) {
        input.value = range[key];
        return;
      }
      onChange({ [key]: input.value });
    };
    const startCounting = () => {
      setBase(calculatorBase(range, range.direction));
      setDays(String(range.days));
      setCounting(true);
    };
    return (
      <div class="dates">
        <input type="date" aria-label={t("Start date")} value={range.from} {...manualDateBounds(range.to)} onChange={(e) => edit("from", e.currentTarget)} />
        <span class="muted">{t("to")}</span>
        <input type="date" aria-label={t("End date")} value={range.to} {...manualDateBounds(range.from)} onChange={(e) => edit("to", e.currentTarget)} />
        <button type="button" class="ghost" onClick={startCounting}>{t("Count days…")}</button>
      </div>
    );
  }

  const dates = rangeByDays(base, range.direction, Number(days));
  const editDays = (input: HTMLInputElement) => {
    setDays(input.value);
    if (validDayCount(input.valueAsNumber)) onChange({ days: input.valueAsNumber });
  };
  return (
    <form class="dates" onSubmit={(e) => {
      e.preventDefault();
      if (!dates) return;
      onChange(dates);
      setCounting(false);
    }}>
      <label>{t("Base date")} <input type="date" required max="9999-12-31" value={base} onInput={(e) => setBase(e.currentTarget.value)} /></label>
      <select aria-label={t("Direction")} value={range.direction} onChange={(e) => onChange({ direction: e.currentTarget.value as Direction })}>
        <option value="backward">{t("Backward")}</option>
        <option value="forward">{t("Forward")}</option>
      </select>
      <label>{t("Days")} <input type="number" required min="1" max={MAX_RANGE_DAYS} value={days} onInput={(e) => editDays(e.currentTarget)} /></label>
      <div class="date-result">
        <output class="muted">{dates ? t("{from} to {to}", dates) : t("Enter a valid date and 1–{max} days.", { max: MAX_RANGE_DAYS })}</output>
        <button type="submit" class="ghost" disabled={!dates}>{t("Apply")}</button>
        <button type="button" class="link" onClick={() => setCounting(false)}>{t("Cancel")}</button>
      </div>
    </form>
  );
}
