"use client";
import { Minus, Plus } from "lucide-react";
import { useState } from "react";

import { Button } from "@/components/ui/button";
import { plural } from "@/lib/dates";
import { GUESTS_MAX, GUESTS_MIN } from "@/lib/limits";

/**
 * Guests from 1 to 10 (005 R6). At a limit the button is aria-disabled, not
 * disabled, so it keeps keyboard focus (R13b).
 */
export function GuestsStepper({
  value: initial = GUESTS_MIN,
  onChange,
  labelId,
  label,
}: {
  value?: number;
  onChange?: (n: number) => void;
  labelId?: string;
  label?: string;
}) {
  const [v, setV] = useState(initial);
  const atMin = v <= GUESTS_MIN;
  const atMax = v >= GUESTS_MAX;
  const step = (d: number) => {
    const next = v + d;
    setV(next);
    onChange?.(next);
  };
  return (
    <div
      role="group"
      aria-labelledby={labelId}
      aria-label={labelId ? undefined : (label ?? "Guests")}
      className="border-input bg-card flex h-11 items-center justify-between gap-1 rounded-md border px-1"
    >
      <Button
        type="button"
        variant="ghost"
        size="icon"
        className="size-9"
        aria-label="Fewer guests"
        aria-disabled={atMin || undefined}
        onClick={() => !atMin && step(-1)}
      >
        <Minus />
      </Button>
      <span
        className="min-w-16 text-center text-sm tabular-nums"
        aria-live="polite"
      >
        {plural(v, "guest", "guests")}
      </span>
      <Button
        type="button"
        variant="ghost"
        size="icon"
        className="size-9"
        aria-label="More guests"
        aria-disabled={atMax || undefined}
        onClick={() => !atMax && step(1)}
      >
        <Plus />
      </Button>
    </div>
  );
}
