"use client";
import * as React from "react";
import { MapPin, Search } from "lucide-react";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Button } from "@/components/ui/button";
import { SEARCH } from "@/fixtures/search";
import { DateRangePicker } from "./date-range-picker";
import { GuestsStepper } from "./guests-stepper";

/** Where, when and who. Local state only until spec 006 wires it to the URL. */
export function SearchForm({ earliest }: { earliest?: Date }) {
  const id = React.useId();
  return (
    <form
      className="grid gap-3 rounded-2xl bg-card p-3 shadow-raised md:grid-cols-[1.3fr_1.6fr_1fr_auto] md:items-end"
      onSubmit={(e) => e.preventDefault()}
    >
      <div className="grid gap-1.5">
        <Label htmlFor={`${id}-city`}>Where</Label>
        <div className="relative">
          <MapPin className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden />
          <Input id={`${id}-city`} className="pl-9" defaultValue={SEARCH.city} />
        </div>
      </div>
      <div className="grid gap-1.5">
        <Label id={`${id}-dates-label`} htmlFor={`${id}-dates`}>Dates</Label>
        <DateRangePicker id={`${id}-dates`} labelId={`${id}-dates-label`} earliest={earliest} value={{ from: SEARCH.checkIn, to: SEARCH.checkOut }} />
      </div>
      <div className="grid gap-1.5">
        <span id={`${id}-guests`} className="text-sm font-medium leading-none">
          Guests
        </span>
        <GuestsStepper value={SEARCH.guests} labelId={`${id}-guests`} />
      </div>
      <Button type="submit" className="md:w-auto md:px-6">
        <Search />
        Search
      </Button>
    </form>
  );
}
