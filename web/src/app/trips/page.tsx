import { Luggage, ServerCrash } from "lucide-react";
import type { Metadata } from "next";
import Link from "next/link";
import { redirect } from "next/navigation";

import { AccountArea } from "@/components/roomlock/account-area";
import { Price } from "@/components/roomlock/price";
import { SiteHeader } from "@/components/roomlock/site-header";
import { EmptyState, ErrorState } from "@/components/roomlock/states";
import { StatusBadge } from "@/components/roomlock/status-badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Separator } from "@/components/ui/separator";
import type { Booking } from "@/fixtures/types";
import { bookingsApi } from "@/lib/api/bookings";
import { readSession } from "@/lib/api/session";
import { plural, stayLabel } from "@/lib/dates";
import { loginHref } from "@/lib/safe-next";

export const metadata: Metadata = {
  title: "My trips · Roomlock",
  robots: { index: false },
};

/** The API returns at most this many bookings, newest first (010 R13). */
const LIST_MAX = 50;
/** A plain link, so Try again loads the page afresh. */
const TRIPS = "/trips";

/** My trips (spec 011 R16). Rendered per request, never cached (R18). */
export default async function TripsPage() {
  const session = await readSession();
  if (!session) redirect(loginHref(TRIPS));
  const list = await bookingsApi.listBookings({ session });
  if (list.kind === "unauthorized") redirect(loginHref(TRIPS));
  return (
    <>
      <SiteHeader homeHref="/" account={<AccountArea here="/trips" />} />
      <main className="mx-auto max-w-2xl space-y-6 px-4 py-6">
        <h1 className="font-display text-2xl font-extrabold">My trips</h1>
        {list.kind === "ok" ? (
          <Trips bookings={list.data.data} />
        ) : (
          <ErrorState
            icon={ServerCrash}
            title="We couldn't load your trips"
            help="Something went wrong on our side."
            action={
              <Button asChild>
                <Link href={TRIPS}>Try again</Link>
              </Button>
            }
          />
        )}
      </main>
    </>
  );
}

function Trips({ bookings }: { bookings: Booking[] }) {
  if (bookings.length === 0)
    return (
      <EmptyState
        icon={Luggage}
        title="No trips yet"
        help="Rooms you book show up here."
        action={
          <Button variant="outline" asChild>
            <Link href="/">Find a room</Link>
          </Button>
        }
      />
    );
  return (
    <>
      {/* In the API's order: newest first (R16). */}
      <Card className="gap-0 px-4 py-0">
        <ul>
          {bookings.map((b, i) => (
            <li key={b.id}>
              {i > 0 && <Separator />}
              <TripRow booking={b} />
            </li>
          ))}
        </ul>
      </Card>
      {bookings.length === LIST_MAX && (
        <p className="text-muted-foreground text-sm">
          Showing your 50 most recent bookings.
        </p>
      )}
    </>
  );
}

function TripRow({ booking: b }: { booking: Booking }) {
  return (
    <Link
      href={`/trips/${b.id}`}
      className="hover:bg-accent focus-visible:ring-ring -mx-4 flex items-center justify-between gap-4 px-4 py-4 outline-none focus-visible:ring-[3px]"
    >
      <div className="min-w-0 space-y-1">
        {/* The status badge sits next to the hotel it describes. */}
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span className="font-display text-primary font-bold">
            {b.hotelName}
          </span>
          <StatusBadge status={b.status} />
        </div>
        <p className="text-sm">{b.roomTypeName}</p>
        <p className="text-muted-foreground text-sm">
          {stayLabel(b.checkIn, b.checkOut)} ·{" "}
          {plural(b.nights, "night", "nights")} ·{" "}
          {plural(b.guests, "guest", "guests")}
        </p>
      </div>
      <Price
        amount={b.totalPrice}
        className="font-display shrink-0 text-right font-extrabold tabular-nums"
      />
    </Link>
  );
}
