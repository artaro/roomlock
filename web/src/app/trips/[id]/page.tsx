import { SearchX, ServerCrash } from "lucide-react";
import type { Metadata } from "next";
import Link from "next/link";
import { notFound, redirect } from "next/navigation";

import { AccountArea } from "@/components/roomlock/account-area";
import { SiteHeader } from "@/components/roomlock/site-header";
import { EmptyState, ErrorState } from "@/components/roomlock/states";
import { StatusBadge } from "@/components/roomlock/status-badge";
import { StaySummary } from "@/components/roomlock/stay-summary";
import { Button } from "@/components/ui/button";
import type { Booking } from "@/fixtures/types";
import { bookingsApi } from "@/lib/api/bookings";
import { readSession } from "@/lib/api/session";
import { stayHref } from "@/lib/booking-fields";
import { CANCEL, FAILURE_MESSAGES, refundLine } from "@/lib/booking-messages";
import { dayBefore, dayLabelOf } from "@/lib/dates";
import { isId } from "@/lib/ids";
import { loginHref } from "@/lib/safe-next";

import { CancelDialog } from "./cancel-dialog";
import { PollPending } from "./poll-pending";

export const metadata: Metadata = {
  title: "Your trip · Roomlock",
  robots: { index: false },
};

type Props = { params: Promise<{ id: string }> };

/** One trip (spec 011 R14). Rendered per request, never cached (R18). */
export default async function TripPage({ params }: Props) {
  const { id } = await params;
  if (!isId(id)) notFound();
  const here = `/trips/${id}`;
  const session = await readSession();
  if (!session) redirect(loginHref(here));
  return (
    <>
      <SiteHeader homeHref="/" account={<AccountArea here={here} />} />
      <main className="mx-auto max-w-xl space-y-6 px-4 py-6">
        <Trip id={id} here={here} session={session} />
      </main>
    </>
  );
}

const HEADINGS: Record<Booking["status"], string> = {
  confirmed: "You're booked",
  pending: "Confirming your payment",
  failed: "Your payment didn't go through",
  cancelled: "Booking cancelled",
};

/**
 * Cancelling a confirmed booking (R15): only before check-in day in UTC,
 * compared as `YYYY-MM-DD` strings on the server (P8).
 */
function CancelSection({ booking: b }: { booking: Booking }) {
  const todayUTC = new Date().toISOString().slice(0, 10);
  if (todayUTC >= b.checkIn) return <p className="text-sm">{CANCEL.closed}</p>;
  return (
    <div className="space-y-3">
      <p className="text-sm">
        {b.freeCancellation
          ? `Free cancellation until 23:59 UTC on ${dayLabelOf(dayBefore(b.checkIn))}.`
          : "This room doesn't have free cancellation."}
      </p>
      <CancelDialog
        bookingId={b.id}
        freeCancellation={b.freeCancellation}
        totalPrice={b.totalPrice}
      />
    </div>
  );
}

async function Trip({
  id,
  here,
  session,
}: {
  id: string;
  here: string;
  session: string;
}) {
  const got = await bookingsApi.getBooking(id, { session });
  if (got.kind === "unauthorized") redirect(loginHref(here));
  if (got.kind === "invalid" && got.field === "id") notFound();
  if (got.kind === "not_found")
    return (
      <EmptyState
        icon={SearchX}
        level={1}
        title="We couldn't find this trip"
        help="It may belong to another account, or the link may be wrong."
        action={
          <Button variant="outline" asChild>
            <Link href="/trips">Go to My trips</Link>
          </Button>
        }
      />
    );
  if (got.kind !== "ok")
    return (
      <>
        <h1 className="sr-only">Your trip</h1>
        <ErrorState
          icon={ServerCrash}
          title="We couldn't load this trip"
          help="Something went wrong on our side."
          action={
            <Button asChild>
              <a href={here}>Try again</a>
            </Button>
          }
        />
      </>
    );

  const b = got.data.data;
  const refund = b.status === "cancelled" ? refundLine(b) : null;
  return (
    <>
      <h1 className="font-display text-2xl font-extrabold">
        {HEADINGS[b.status]}
      </h1>
      {b.status === "pending" && (
        <p className="text-sm">
          The bank hasn&apos;t answered yet. This usually takes under a minute,
          and you won&apos;t be charged twice.
        </p>
      )}
      {b.status === "failed" && (
        <p className="text-sm">
          {FAILURE_MESSAGES[b.failureReason ?? ""] ??
            FAILURE_MESSAGES.provider_unavailable}
        </p>
      )}
      {refund && <p className="text-sm">{refund}</p>}
      <StaySummary
        hotelName={b.hotelName}
        hotelHref={`/hotels/${b.hotelId}`}
        badge={<StatusBadge status={b.status} />}
        roomName={b.roomTypeName}
        freeCancellation={b.freeCancellation}
        checkIn={b.checkIn}
        checkOut={b.checkOut}
        nights={b.nights}
        guests={b.guests}
        totalPrice={b.totalPrice}
      />
      {b.status === "confirmed" && <CancelSection booking={b} />}
      {b.status === "pending" && <PollPending />}
      {b.status === "failed" && (
        <Button variant="outline" asChild>
          <Link
            href={stayHref(b.hotelId, {
              checkIn: b.checkIn,
              checkOut: b.checkOut,
              guests: String(b.guests),
            })}
          >
            Choose dates again
          </Link>
        </Button>
      )}
    </>
  );
}
