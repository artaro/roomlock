"use client";
import * as React from "react";
import { Minus, Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { GUESTS_MAX, GUESTS_MIN } from "@/lib/limits";

export function GuestsStepper({ value: initial = 1, labelId }: { value?: number; labelId?: string }) {
  const [v, setV] = React.useState(initial);
  const atMin = v <= GUESTS_MIN, atMax = v >= GUESTS_MAX;
  return (
    <div role="group" aria-labelledby={labelId} className="flex h-10 items-center justify-between gap-1 rounded-md border border-input bg-background px-1">
      <Button type="button" variant="ghost" size="icon" className="size-8" aria-label="Fewer guests" aria-disabled={atMin || undefined} onClick={() => !atMin && setV(v - 1)}><Minus /></Button>
      <span className="min-w-16 text-center text-sm tabular-nums" aria-live="polite">{v} {v === 1 ? "guest" : "guests"}</span>
      <Button type="button" variant="ghost" size="icon" className="size-8" aria-label="More guests" aria-disabled={atMax || undefined} onClick={() => !atMax && setV(v + 1)}><Plus /></Button>
    </div>
  );
}
