import type { Metadata } from "next";
import { ArrowLeft, SearchX, ServerCrash } from "lucide-react";
import { SiteHeader } from "@/components/roomlock/site-header";
import { DateRangePicker } from "@/components/roomlock/date-range-picker";
import { GuestsStepper } from "@/components/roomlock/guests-stepper";
import { HotelOverview, RoomList } from "@/components/roomlock/hotel-overview";
import { HotelPhoto } from "@/components/roomlock/hotel-photo";
import { EmptyState, ErrorState } from "@/components/roomlock/states";
import { Card } from "@/components/ui/card";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { hotelAvailable, hotelNoDates, hotelNoFit, NO_FIT_GUESTS } from "@/fixtures/hotel";
import { MOCKUP_EARLIEST, SEARCH } from "@/fixtures/search";
import { mockupState, type SearchParams } from "@/lib/mockup-state";

// The hotel page mockup (spec 005 R8). not-found renders inside the page with
// status 200: these are design pages, so notFound() would hide the mockup.
export const metadata: Metadata = { title: "Hotel mockup · Roomlock", robots: { index: false } };

const STATES = ["available", "no-dates", "no-fit", "not-found", "loading", "error"] as const;

export default async function HotelMockup({ searchParams }: { searchParams: SearchParams }) {
  const state = await mockupState(searchParams, STATES);
  const detail = state === "no-dates" ? hotelNoDates : state === "no-fit" ? hotelNoFit : hotelAvailable;
  const guests = state === "no-fit" ? NO_FIT_GUESTS : SEARCH.guests;
  // no-dates keeps the real clock, so the empty picker opens on the real earliest check-in (R13a).
  const dates = state === "no-dates" ? undefined : { from: SEARCH.checkIn, to: SEARCH.checkOut };
  return (
    <>
      <SiteHeader />
      <main className="mx-auto max-w-4xl space-y-6 px-4 py-6" data-state={state}>
        <a href="/design/mockups/search" className="inline-flex min-h-6 items-center gap-1 rounded-sm text-sm text-primary outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring">
          <ArrowLeft className="size-4" aria-hidden />
          Back to results
        </a>
        {state === "not-found" && (
          <>
            <h1 className="sr-only">Hotel not found</h1>
            <EmptyState icon={SearchX} title="Hotel not found" help="This hotel may have been removed. Search again to find somewhere similar." action="Back to search" />
          </>
        )}
        {state === "error" && (
          <>
            <h1 className="sr-only">Hotel</h1>
            <ErrorState icon={ServerCrash} title="We couldn't load this hotel" help="Something went wrong on our side." action="Try again" />
          </>
        )}
        {state === "loading" && (
          <div className="space-y-4" role="status" aria-busy="true" aria-label="Loading hotel">
            <Skeleton className="aspect-[16/9] w-full rounded-xl sm:aspect-[21/9]" />
            <Skeleton className="h-8 w-2/3" />
            <Skeleton className="h-4 w-40" />
            <Skeleton className="h-16 w-full" />
            <Card className="space-y-4 p-4">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-12 w-full" />)}</Card>
          </div>
        )}
        {(state === "available" || state === "no-dates" || state === "no-fit") && (
          <>
            <HotelPhoto className="aspect-[16/9] w-full rounded-xl sm:aspect-[21/9]" />
            <HotelOverview hotel={detail.data} />
            <div className="sticky top-0 z-10 -mx-4 border-y bg-background px-4 py-3 sm:mx-0 sm:rounded-xl sm:border">
              <div className="grid gap-3 sm:grid-cols-[1.6fr_1fr] sm:items-end">
                <div className="grid gap-1.5">
                  <Label id="stay-dates-label" htmlFor="stay-dates">Dates</Label>
                  <DateRangePicker id="stay-dates" labelId="stay-dates-label" value={dates} earliest={dates ? MOCKUP_EARLIEST : undefined} />
                </div>
                <div className="grid gap-1.5">
                  <span id="stay-guests-label" className="text-sm font-medium leading-none">Guests</span>
                  <GuestsStepper labelId="stay-guests-label" value={guests} />
                </div>
              </div>
            </div>
            <section aria-labelledby="rooms-heading" className="space-y-2">
              <h2 id="rooms-heading" className="font-display text-lg font-extrabold">Rooms</h2>
              <RoomList rooms={detail.data.roomTypes} nights={detail.meta.nights} guests={guests} />
            </section>
          </>
        )}
      </main>
    </>
  );
}
