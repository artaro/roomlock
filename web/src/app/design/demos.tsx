"use client";
// Small client islands for /design: the parts that need state or Date logic.
import { useState } from "react";
import type { DateRange } from "react-day-picker";
import { Calendar } from "@/components/ui/calendar";
import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";

const day = (d: number) => new Date(2027, 0, d);

export function CalendarDemo() {
  const [range, setRange] = useState<DateRange | undefined>({ from: day(15), to: day(17) });
  return (
    <Calendar
      mode="range"
      defaultMonth={day(1)}
      selected={range}
      onSelect={setRange}
      disabled={{ before: day(5) }}
      className="w-fit rounded-xl bg-card shadow-raised p-3"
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
        Popovers hold the date picker. They sit on <code>--popover</code> with the overlay shadow.
      </PopoverContent>
    </Popover>
  );
}
