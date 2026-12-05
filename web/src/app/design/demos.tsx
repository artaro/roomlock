"use client";
// Small client islands for /design: the parts that need state or Date logic.
import { useState } from "react";
import type { DateRange } from "react-day-picker";

import { DateRangePicker } from "@/components/roomlock/date-range-picker";
import { SearchForm } from "@/components/roomlock/search-form";
import { Button } from "@/components/ui/button";
import { Calendar } from "@/components/ui/calendar";
import { Label } from "@/components/ui/label";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import { SEARCH_VALUES } from "@/fixtures/search";
import type { Range } from "@/lib/dates";

const day = (d: number) => new Date(2027, 0, d);

export function CalendarDemo() {
  const [range, setRange] = useState<DateRange | undefined>({
    from: day(15),
    to: day(17),
  });
  return (
    <Calendar
      mode="range"
      defaultMonth={day(1)}
      selected={range}
      onSelect={setRange}
      disabled={{ before: day(5) }}
      className="bg-card shadow-raised w-fit rounded-xl p-3"
    />
  );
}

export function PopoverDemo() {
  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button variant="outline">Open popover</Button>
      </PopoverTrigger>
      <PopoverContent className="w-64 text-sm">
        Popovers hold the date picker. They sit on <code>--popover</code> with
        the overlay shadow.
      </PopoverContent>
    </Popover>
  );
}

// Product components with fixed dates, so /design looks the same any day.
const EARLIEST = day(5);

export function DateRangePickerDemos() {
  return (
    <div className="grid max-w-3xl gap-4 sm:grid-cols-2">
      {[
        ["Empty", undefined],
        ["Check-in only", { from: day(15) }],
        ["Full range", { from: day(15), to: day(17) }],
        [
          "30 nights, the longest stay",
          { from: day(15), to: new Date(2027, 1, 14) },
        ],
      ].map(([label, value], i) => (
        <div key={i} className="grid gap-1.5">
          <Label id={`drp-${i}-label`} htmlFor={`drp-${i}`}>
            {label as string}
          </Label>
          <DateRangePicker
            id={`drp-${i}`}
            labelId={`drp-${i}-label`}
            earliest={EARLIEST}
            value={value as Range | undefined}
          />
        </div>
      ))}
    </div>
  );
}

export function SearchFormDemo() {
  return <SearchForm earliest={EARLIEST} initial={SEARCH_VALUES} />;
}
