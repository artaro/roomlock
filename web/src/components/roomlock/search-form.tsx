"use client";
import { MapPin, Search } from "lucide-react";
import { type FormEvent, useId, useRef, useState } from "react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { fromISODate, type Range, toISODate } from "@/lib/dates";

import { DateRangePicker } from "./date-range-picker";
import { GuestsStepper } from "./guests-stepper";

/** Where, when and who. Dates are YYYY-MM-DD strings (006 R6). */
export type SearchFormValues = {
  city: string;
  checkIn?: string;
  checkOut?: string;
  guests: number;
};

const CITY_MAX = 100;

/**
 * The search form (006 R7). Submit checks the city, then the dates, shows the
 * first error under its field and focuses it; a valid submit calls onSearch.
 * The mockups pass no onSearch, so there submit does nothing.
 */
export function SearchForm({
  earliest,
  initial,
  onSearch,
}: {
  earliest?: Date;
  initial: SearchFormValues;
  onSearch?: (v: Required<SearchFormValues>) => void;
}) {
  const id = useId();
  const [city, setCity] = useState(initial.city);
  const [range, setRange] = useState<Range | undefined>(() => {
    const from = fromISODate(initial.checkIn);
    const to = fromISODate(initial.checkOut);
    return from ? { from, to } : undefined;
  });
  const [guests, setGuests] = useState(initial.guests);
  const [error, setError] = useState<{
    field: "city" | "dates";
    message: string;
  } | null>(null);
  const cityRef = useRef<HTMLInputElement>(null);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!onSearch) return;
    const trimmed = city.trim();
    if (trimmed === "") {
      setError({ field: "city", message: "Enter a city" });
      cityRef.current?.focus();
      return;
    }
    if (!range?.from || !range.to) {
      setError({ field: "dates", message: "Add your dates" });
      document.getElementById(`${id}-dates`)?.focus();
      return;
    }
    setError(null);
    onSearch({
      city: trimmed,
      checkIn: toISODate(range.from),
      checkOut: toISODate(range.to),
      guests,
    });
  };

  const cityError = error?.field === "city" ? `${id}-city-error` : undefined;
  const datesError = error?.field === "dates" ? `${id}-dates-error` : undefined;
  return (
    <form
      className="bg-card shadow-raised grid gap-3 rounded-2xl p-3 md:grid-cols-[1.3fr_1.6fr_1fr_auto] md:items-start"
      onSubmit={submit}
      noValidate
    >
      <div className="grid gap-1.5">
        <Label htmlFor={`${id}-city`}>Where</Label>
        <div className="relative">
          <MapPin
            className="text-muted-foreground pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2"
            aria-hidden
          />
          <Input
            ref={cityRef}
            id={`${id}-city`}
            name="city"
            className="pl-9"
            maxLength={CITY_MAX}
            value={city}
            onChange={(e) => setCity(e.target.value)}
            aria-invalid={cityError ? true : undefined}
            aria-describedby={cityError}
          />
        </div>
        {cityError && (
          <p id={cityError} className="text-destructive text-xs">
            {error!.message}
          </p>
        )}
      </div>
      <div className="grid gap-1.5">
        <Label id={`${id}-dates-label`} htmlFor={`${id}-dates`}>
          Dates
        </Label>
        <DateRangePicker
          id={`${id}-dates`}
          labelId={`${id}-dates-label`}
          earliest={earliest}
          value={range}
          onChange={setRange}
          errorId={datesError}
        />
        {datesError && (
          <p id={datesError} className="text-destructive text-xs">
            {error!.message}
          </p>
        )}
      </div>
      <div className="grid gap-1.5">
        <span id={`${id}-guests`} className="text-sm leading-none font-medium">
          Guests
        </span>
        <GuestsStepper
          value={guests}
          onChange={setGuests}
          labelId={`${id}-guests`}
        />
      </div>
      {/* Aligned with the controls, below the labels' row on desktop. */}
      <Button type="submit" className="md:mt-5 md:w-auto md:px-6">
        <Search />
        Search
      </Button>
    </form>
  );
}
