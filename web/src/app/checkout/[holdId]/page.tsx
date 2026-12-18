import { CircleCheck, ServerCrash } from "lucide-react";
import type { Metadata } from "next";
import Link from "next/link";
import { notFound, redirect } from "next/navigation";

import { AccountArea } from "@/components/roomlock/account-area";
import { HoldEnded, HoldNotFound } from "@/components/roomlock/hold-states";
import { SiteHeader } from "@/components/roomlock/site-header";
import { EmptyState, ErrorState } from "@/components/roomlock/states";
import { StaySummary } from "@/components/roomlock/stay-summary";
import { Button } from "@/components/ui/button";
import { bookingsApi } from "@/lib/api/bookings";
import { readSession } from "@/lib/api/session";
import { stayHref } from "@/lib/booking-fields";
import { isId } from "@/lib/ids";
import { loginHref } from "@/lib/safe-next";

import { CheckoutForms } from "./checkout-forms";

export const metadata: Metadata = {
  title: "Checkout · Roomlock",
  robots: { index: false },
};

type Props = { params: Promise<{ holdId: string }> };

/**
 * Checkout (spec 011 R9 to R13). Rendered per request from the session
 * cookie, so it is never cached (R18). The id is checked before anything
 * else, so a malformed one is not found without an API call (R9).
 */
export default async function CheckoutPage({ params }: Props) {
  const { holdId } = await params;
  if (!isId(holdId)) notFound();
  const here = `/checkout/${holdId}`;
  const session = await readSession();
  if (!session) redirect(loginHref(here));
  return (
    <>
      <SiteHeader homeHref="/" account={<AccountArea here={here} />} />
      <main className="mx-auto max-w-xl space-y-6 px-4 py-6">
        <Checkout holdId={holdId} here={here} session={session} />
      </main>
    </>
  );
}

function LoadError({ here }: { here: string }) {
  return (
    <>
      <h1 className="sr-only">Checkout</h1>
      <ErrorState
        icon={ServerCrash}
        title="We couldn't load this checkout"
        help="Something went wrong on our side. Your hold keeps running while you try again."
        action={
          // A full reload of the same URL: the hold may have changed meanwhile.
          <Button asChild>
            <a href={here}>Try again</a>
          </Button>
        }
      />
    </>
  );
}

/**
 * A paid hold leads to its booking, found among the newest 50 (R9). R11
 * and R13 send hold_booked here, so this lookup lives in one place.
 */
async function BookedHold({
  holdId,
  here,
  session,
}: {
  holdId: number;
  here: string;
  session: string;
}) {
  const list = await bookingsApi.listBookings({ session });
  if (list.kind === "unauthorized") redirect(loginHref(here));
  const booking =
    list.kind === "ok"
      ? list.data.data.find((b) => b.holdId === holdId)
      : undefined;
  if (booking) redirect(`/trips/${booking.id}`);
  return (
    <>
      <h1 className="sr-only">Checkout</h1>
      <EmptyState
        icon={CircleCheck}
        title="This hold has already been paid for."
        help="Your booking is in My trips."
        action={
          <Button variant="outline" asChild>
            <Link href="/trips">Go to My trips</Link>
          </Button>
        }
      />
    </>
  );
}

async function Checkout({
  holdId,
  here,
  session,
}: {
  holdId: string;
  here: string;
  session: string;
}) {
  const got = await bookingsApi.getHold(holdId, { session });
  if (got.kind === "unauthorized") redirect(loginHref(here));
  if (got.kind === "invalid" && got.field === "id") notFound();
  if (got.kind === "not_found")
    return (
      <>
        <h1 className="sr-only">Checkout</h1>
        <HoldNotFound />
      </>
    );
  if (got.kind !== "ok") return <LoadError here={here} />;
  const hold = got.data.data;
  const hotelHref = stayHref(hold.hotelId, {
    checkIn: hold.checkIn,
    checkOut: hold.checkOut,
    guests: String(hold.guests),
  });

  if (hold.status === "booked")
    return <BookedHold holdId={hold.id} here={here} session={session} />;

  const hotel = await bookingsApi.getHotel(String(hold.hotelId), {});
  if (hotel.kind === "unauthorized") redirect(loginHref(here));
  const room =
    hotel.kind === "ok"
      ? hotel.data.data.roomTypes.find((r) => r.id === hold.roomTypeId)
      : undefined;
  if (hotel.kind !== "ok" || !room) return <LoadError here={here} />;

  // The server's clock decides the time left (R10); the browser only counts down.
  const remainingMs = Math.max(0, Date.parse(hold.expiresAt) - Date.now());
  const active = hold.status === "active" && remainingMs > 0;
  return (
    <>
      <h1 className="font-display text-2xl font-extrabold">
        {active ? "Pay for your room" : "Checkout"}
      </h1>
      <StaySummary
        hotelName={hotel.data.data.name}
        hotelHref={hotelHref}
        roomName={room.name}
        freeCancellation={room.freeCancellation}
        breakfastIncluded={room.breakfastIncluded}
        checkIn={hold.checkIn}
        checkOut={hold.checkOut}
        nights={hold.nights}
        guests={hold.guests}
        totalPrice={hold.totalPrice}
      />
      {active ? (
        <CheckoutForms
          hold={{
            holdId: hold.id,
            hotelId: hold.hotelId,
            checkIn: hold.checkIn,
            checkOut: hold.checkOut,
            guests: hold.guests,
            totalPrice: hold.totalPrice,
          }}
          remainingMs={remainingMs}
          // One key per payment attempt, made by the server (R11).
          payKey={crypto.randomUUID()}
          hotelHref={hotelHref}
        />
      ) : (
        <HoldEnded
          hotelHref={hotelHref}
          released={hold.status === "released"}
        />
      )}
    </>
  );
}
