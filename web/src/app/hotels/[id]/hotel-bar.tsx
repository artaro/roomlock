"use client";
import { useRouter } from "next/navigation";
import { useState } from "react";

import { DateRangePicker } from "@/components/roomlock/date-range-picker";
import { GuestsStepper } from "@/components/roomlock/guests-stepper";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { fromISODate, type Range, toISODate } from "@/lib/dates";
import { hotelHref } from "@/lib/search-url";

/**
 * The hotel page's dates and guests (006 R19). Update stays aria-disabled
 * until the values differ from where the bar started; the page keys the bar
 * by its URL, so Back and Forward reset it.
 */
export function HotelBar({
  id,
  checkIn,
  checkOut,
  guests,
}: {
  id: string;
  checkIn?: string;
  checkOut?: string;
  guests: number;
}) {
  const router = useRouter();
  const [range, setRange] = useState<Range | undefined>(() => {
    const from = fromISODate(checkIn);
    const to = fromISODate(checkOut);
    return from && to ? { from, to } : undefined;
  });
  const [count, setCount] = useState(guests);
  const [error, setError] = useState<string | null>(null);
  // The page passes dates only when both are valid days (R15, R17).
  const start = { checkIn, checkOut };
  const chosen = {
    checkIn: range?.from ? toISODate(range.from) : undefined,
    checkOut: range?.to ? toISODate(range.to) : undefined,
  };
  const changed =
    chosen.checkIn !== start.checkIn ||
    chosen.checkOut !== start.checkOut ||
    count !== guests;

  const update = () => {
    if (!changed) return;
    if (chosen.checkIn && !chosen.checkOut) {
      setError("Add your check-out date");
      return;
    }
    setError(null);
    router.push(hotelHref(id, { ...chosen, guests: count }));
  };

  return (
    <div className="bg-background sticky top-0 z-10 -mx-4 border-y px-4 py-3 sm:mx-0 sm:rounded-xl sm:border">
      <div className="grid gap-3 sm:grid-cols-[1.6fr_1fr_auto] sm:items-start">
        <div className="grid gap-1.5">
          <Label id="stay-dates-label" htmlFor="stay-dates">
            Dates
          </Label>
          <DateRangePicker
            id="stay-dates"
            labelId="stay-dates-label"
            value={range}
            onChange={(r) => {
              setRange(r);
              setError(null);
            }}
            errorId={error ? "stay-dates-error" : undefined}
          />
          {error && (
            <p id="stay-dates-error" className="text-destructive text-xs">
              {error}
            </p>
          )}
        </div>
        <div className="grid gap-1.5">
          <span
            id="stay-guests-label"
            className="text-sm leading-none font-medium"
          >
            Guests
          </span>
          <GuestsStepper
            labelId="stay-guests-label"
            value={count}
            onChange={setCount}
          />
        </div>
        <Button
          variant="outline"
          className="sm:mt-5"
          aria-disabled={!changed || undefined}
          onClick={update}
        >
          Update
        </Button>
      </div>
    </div>
  );
}
