"use client";
import { useCallback, useEffect, useRef, useState } from "react";

import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { type PriceRangeError, validatePriceRange } from "@/lib/price-range";

/**
 * Min and max total price (005 R7). Validates when a field loses focus and
 * when its form is submitted, never on each keystroke, and reports validity
 * to the parent.
 */
export function PriceRangeInput({
  min: min0 = "",
  max: max0 = "",
  idPrefix = "price",
  validateNow,
  onValidityChange,
  onChange,
  onCommit,
}: {
  min?: string;
  max?: string;
  idPrefix?: string;
  /** Show the error for the initial values at once (/design's error states). */
  validateNow?: boolean;
  onValidityChange?: (valid: boolean) => void;
  /** Every edit, for a parent that holds the values (006 R13's Sheet). */
  onChange?: (min: string, max: string) => void;
  /** After a check that passed: on blur and on submit (Enter) (006 R13's side panel). */
  onCommit?: (min: string, max: string) => void;
}) {
  const [min, setMin] = useState(min0);
  const [max, setMax] = useState(max0);
  const [err, setErr] = useState<PriceRangeError | null>(() =>
    validateNow ? validatePriceRange(min0, max0) : null
  );
  const ref = useRef<HTMLFieldSetElement>(null);
  const values = useRef({ min, max });
  useEffect(() => {
    values.current = { min, max };
  }, [min, max]);

  const check = useCallback(() => {
    const e = validatePriceRange(values.current.min, values.current.max);
    setErr(e);
    onValidityChange?.(e === null);
    if (e === null) onCommit?.(values.current.min, values.current.max);
    return e;
  }, [onValidityChange, onCommit]);

  // Validate on submit of the enclosing form, if there is one.
  useEffect(() => {
    const form = ref.current?.form;
    if (!form) return;
    form.addEventListener("submit", check);
    return () => form.removeEventListener("submit", check);
  }, [check]);

  const field = (
    key: "min" | "max",
    label: string,
    val: string,
    set: (s: string) => void
  ) => {
    const id = `${idPrefix}-${key}`;
    const bad = err?.field === key;
    return (
      <div className="grid min-w-0 gap-1.5">
        <Label htmlFor={id}>{label}</Label>
        <div className="relative">
          <span
            className="text-muted-foreground pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-sm"
            aria-hidden
          >
            ฿
          </span>
          <Input
            id={id}
            inputMode="decimal"
            className="pl-7"
            placeholder={key === "min" ? "No min" : "No max"}
            value={val}
            onChange={(e) => {
              set(e.target.value);
              const next = { ...values.current, [key]: e.target.value };
              onChange?.(next.min, next.max);
            }}
            onBlur={check}
            // Enter applies too (006 R13). A form with two fields and no submit
            // button never submits on Enter, so it's handled here.
            onKeyDown={(e) => {
              if (
                e.key === "Enter" &&
                !e.currentTarget.form?.querySelector('[type="submit"]')
              ) {
                e.preventDefault();
                check();
              }
            }}
            aria-invalid={bad || undefined}
            aria-describedby={bad ? `${id}-error` : undefined}
          />
        </div>
        {bad && (
          <p id={`${id}-error`} className="text-destructive text-xs">
            {err.message}
          </p>
        )}
      </div>
    );
  };

  return (
    <fieldset ref={ref} className="grid grid-cols-2 gap-3">
      <legend className="sr-only">Total price</legend>
      {field("min", "Min price", min, setMin)}
      {field("max", "Max price", max, setMax)}
    </fieldset>
  );
}
