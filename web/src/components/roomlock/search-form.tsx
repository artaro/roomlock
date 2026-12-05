"use client";
import { MapPin, Search } from "lucide-react";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Button } from "@/components/ui/button";
import { DateRangePicker } from "./date-range-picker";
import { GuestsStepper } from "./guests-stepper";

export const EARLIEST = new Date(2027, 0, 8);
export const RANGE = { from: new Date(2027, 0, 15), to: new Date(2027, 0, 17) };

export function SearchForm({ openDates }: { openDates?: boolean }) {
  return (
    <form className="grid gap-3 rounded-2xl bg-card p-3 shadow-raised md:grid-cols-[1.3fr_1.6fr_1fr_auto] md:items-end" onSubmit={(e) => e.preventDefault()}>
      <div className="grid gap-1.5">
        <Label htmlFor="city">Where</Label>
        <div className="relative">
          <MapPin className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden />
          <Input id="city" className="pl-9" defaultValue="Bangkok" />
        </div>
      </div>
      <div className="grid gap-1.5">
        <Label htmlFor="dates">Dates</Label>
        <DateRangePicker id="dates" earliest={EARLIEST} value={RANGE} defaultOpen={openDates} />
      </div>
      <div className="grid gap-1.5">
        <span id="guests-label" className="text-sm font-medium leading-none">Guests</span>
        <GuestsStepper value={2} labelId="guests-label" />
      </div>
      <Button type="submit" className="md:w-auto md:px-6"><Search />Search</Button>
    </form>
  );
}
