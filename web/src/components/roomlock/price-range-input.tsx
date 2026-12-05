"use client";
import * as React from "react";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

const RE = /^[0-9]{1,10}(\.[0-9]{1,2})?$/;
export function validatePriceRange(min: string, max: string): { field: "min" | "max"; msg: string } | null {
  const a = min.trim(), b = max.trim();
  if (a && !RE.test(a)) return { field: "min", msg: "Enter an amount like 1500 or 1500.50" };
  if (b && !RE.test(b)) return { field: "max", msg: "Enter an amount like 1500 or 1500.50" };
  if (a && b && Number(b) < Number(a)) return { field: "max", msg: "Max must not be less than min" };
  return null;
}

export function PriceRangeInput({ min: m0 = "", max: x0 = "", idPrefix = "price", validateNow }: { min?: string; max?: string; idPrefix?: string; validateNow?: boolean }) {
  const [min, setMin] = React.useState(m0), [max, setMax] = React.useState(x0);
  const [err, setErr] = React.useState(validateNow ? validatePriceRange(m0, x0) : null);
  const check = () => setErr(validatePriceRange(min, max));
  const field = (key: "min" | "max", label: string, val: string, set: (s: string) => void) => {
    const id = `${idPrefix}-${key}`, bad = err?.field === key;
    return (
      <div className="grid min-w-0 gap-1.5">
        <Label htmlFor={id}>{label}</Label>
        <div className="relative">
          <span className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-sm text-muted-foreground" aria-hidden>฿</span>
          <Input id={id} inputMode="decimal" className="pl-7" placeholder={key === "min" ? "No min" : "No max"} value={val} onChange={(e) => set(e.target.value)} onBlur={check} aria-invalid={bad || undefined} aria-describedby={bad ? `${id}-err` : undefined} />
        </div>
        {bad && <p id={`${id}-err`} className="text-xs text-destructive">{err!.msg}</p>}
      </div>
    );
  };
  return (
    <fieldset className="grid grid-cols-2 gap-3">
      <legend className="sr-only">Total price</legend>
      {field("min", "Min price", min, setMin)}
      {field("max", "Max price", max, setMax)}
    </fieldset>
  );
}
