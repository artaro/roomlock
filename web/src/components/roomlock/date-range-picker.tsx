"use client";
import * as React from "react";
import type { DateRange } from "react-day-picker";
import { CalendarDays } from "lucide-react";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import dynamic from "next/dynamic";
import { cn } from "@/lib/utils";
import { NIGHTS_MAX } from "@/lib/limits";

// Loaded only when the picker opens, so react-day-picker stays out of First Load JS (R16).
const Calendar = dynamic(() => import("@/components/ui/calendar").then((m) => m.Calendar), {
  ssr: false,
  loading: () => <div className="h-[340px] w-[296px] animate-pulse rounded-md bg-muted" aria-hidden />,
});

const fmt = (d: Date) => d.toLocaleDateString("en-GB", { weekday: "short", day: "numeric", month: "short" });
const nightsBetween = (a: Date, b: Date) => Math.round((Date.UTC(b.getFullYear(), b.getMonth(), b.getDate()) - Date.UTC(a.getFullYear(), a.getMonth(), a.getDate())) / 864e5);
const addDays = (d: Date, n: number) => new Date(d.getFullYear(), d.getMonth(), d.getDate() + n);

export function rangeLabel(r?: DateRange) {
  if (!r?.from) return "Add dates";
  if (!r.to) return `${fmt(r.from)} – Add check-out`;
  const n = nightsBetween(r.from, r.to);
  return `${fmt(r.from)} – ${fmt(r.to)} · ${n} ${n === 1 ? "night" : "nights"}`;
}

export function DateRangePicker({ value, onChange, earliest, defaultOpen, id, className }:
  { value?: DateRange; onChange?: (r?: DateRange) => void; earliest: Date; defaultOpen?: boolean; id?: string; className?: string }) {
  const [range, setRange] = React.useState<DateRange | undefined>(value);
  const set = (r?: DateRange) => { setRange(r); onChange?.(r); };
  const disabled = [
    { before: earliest },
    ...(range?.from && !range.to ? [range.from, { after: addDays(range.from, NIGHTS_MAX) }] : []),
  ];
  return (
    <Popover defaultOpen={defaultOpen}>
      <PopoverTrigger id={id} className={cn("flex h-11 w-full items-center gap-2 rounded-md border border-input bg-card px-3 text-left text-[15px] outline-none focus-visible:ring-[3px] focus-visible:ring-ring", !range?.from && "text-muted-foreground", className)}>
        <CalendarDays className="size-4 shrink-0 text-muted-foreground" aria-hidden />
        <span className="truncate">{rangeLabel(range)}</span>
      </PopoverTrigger>
      <PopoverContent className="w-auto" onOpenAutoFocus={(e) => e.preventDefault()}>
        <Calendar
          mode="range"
          autoFocus
          numberOfMonths={1}
          defaultMonth={range?.from ?? earliest}
          selected={range}
          disabled={disabled}
          onDayClick={(day) => {
            if (!range?.from || range.to || day < range.from) set({ from: day, to: undefined });
            else set({ from: range.from, to: day });
          }}
        />
        <p className="mt-2 px-1 text-xs text-muted-foreground">Stays of 1 to 30 nights.</p>
      </PopoverContent>
    </Popover>
  );
}
