import type { Metadata } from "next";
import { ArrowLeft, BedDouble, MapPin, SearchX, ServerCrash } from "lucide-react";
import { SiteHeader } from "@/components/roomlock/site-header";
import { DateRangePicker } from "@/components/roomlock/date-range-picker";
import { GuestsStepper } from "@/components/roomlock/guests-stepper";
import { RoomTypeRow } from "@/components/roomlock/room-type-row";
import { Rating, Stars } from "@/components/roomlock/rating";
import { EmptyState, ErrorState } from "@/components/roomlock/states";
import { EARLIEST, RANGE } from "@/components/roomlock/search-form";
import { Card } from "@/components/ui/card";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { hotelAvailable, hotelNoDates } from "@/fixtures/hotel";

export const metadata: Metadata = { title: "Hotel mockup · Roomlock", robots: { index: false } };
const STATES = ["available", "no-dates", "no-fit", "not-found", "loading", "error"] as const;
type Sp = Promise<Record<string, string | string[] | undefined>>;
const first = (v: string | string[] | undefined) => (Array.isArray(v) ? v[0] : v);

export default async function HotelMockup({ searchParams }: { searchParams: Sp }) {
  const sp = await searchParams;
  const raw = first(sp.state);
  const state = (STATES as readonly string[]).includes(raw ?? "") ? raw! : "available";
  const h = state === "no-dates" ? hotelNoDates : hotelAvailable;
  const rooms = state === "no-fit" ? [] : h.roomTypes;
  const nights = state === "no-dates" ? null : 2;
  return (
    <>
      <SiteHeader />
      <main className="mx-auto max-w-4xl space-y-6 px-4 py-6">
        <a href="/design/mockups/search" className="inline-flex min-h-6 items-center gap-1 rounded-sm text-sm text-primary outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring"><ArrowLeft className="size-4" aria-hidden />Back to results</a>
        {state === "not-found" && <EmptyState icon={SearchX} title="Hotel not found" help="This hotel may have been removed. Search again to find somewhere similar." action="Back to search" />}
        {state === "error" && <ErrorState icon={ServerCrash} title="We couldn't load this hotel" help="Something went wrong on our side." action="Try again" />}
        {state === "loading" && (
          <div className="space-y-4" aria-busy="true" aria-label="Loading hotel">
            <Skeleton className="h-8 w-2/3" /><Skeleton className="h-4 w-40" /><Skeleton className="h-16 w-full" />
            <Card className="space-y-4 p-4">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-12 w-full" />)}</Card>
          </div>
        )}
        {["available", "no-dates", "no-fit"].includes(state) && (
          <>
            <div className="space-y-2">
              <h1 className="text-2xl font-semibold tracking-tight sm:text-3xl">{h.name}</h1>
              <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-sm text-muted-foreground">
                <Stars n={h.stars} />
                <span className="inline-flex items-center gap-1"><MapPin className="size-3.5" aria-hidden />{h.city}</span>
                {h.lat !== null && h.lng !== null && <a href="#" className="text-primary underline-offset-4 hover:underline">View on map</a>}
              </div>
              <Rating value={h.rating} />
            </div>
            {h.description !== "" && <p className="max-w-prose leading-relaxed">{h.description}</p>}
            <div className="sticky top-0 z-10 -mx-4 border-y bg-background/95 px-4 py-3 backdrop-blur sm:mx-0 sm:rounded-xl sm:border">
              <div className="grid gap-3 sm:grid-cols-[1.6fr_1fr]">
                <div><label htmlFor="stay-dates" className="sr-only">Dates</label><DateRangePicker id="stay-dates" earliest={EARLIEST} value={state === "no-dates" ? undefined : RANGE} /></div>
                <div><span id="stay-guests" className="sr-only">Guests</span><GuestsStepper labelId="stay-guests" value={state === "no-fit" ? 6 : 2} /></div>
              </div>
            </div>
            <section aria-labelledby="rooms-heading">
              <h2 id="rooms-heading" className="mb-1 text-lg font-semibold">Rooms</h2>
              {rooms.length === 0 ? (
                <EmptyState icon={BedDouble} title="No rooms fit 6 guests" help="Try fewer guests, or book two rooms." action="Change guests" />
              ) : (
                <Card className="px-4">
                  {rooms.map((r, i) => (
                    <div key={r.id}>{i > 0 && <Separator />}<RoomTypeRow room={r} nights={nights} /></div>
                  ))}
                </Card>
              )}
            </section>
          </>
        )}
      </main>
    </>
  );
}
