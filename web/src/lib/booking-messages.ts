import type { Booking } from "@/fixtures/types";

import { formatTHB } from "./money";

// The words of spec 011's booking pages, in one place so the actions, the
// pages and the tests say the same thing.

export const RESERVE = {
  taken:
    "Someone just took the last room of that type. Choose another room or other dates.",
  tooManyHolds:
    "You already have 5 rooms on hold. Pay for one or wait: holds end by themselves after 10 minutes.",
  guests: "This room fits fewer guests.",
  checkIn: "These dates have passed. Choose new dates.",
  generic: "We couldn't reserve this room. Please try again.",
} as const;

export const PAY = {
  tooManyBookings:
    "You already have 10 upcoming trips, the most one account can have.",
  lostTouch:
    "We lost touch with the payment service, so we don't know yet if you paid. Check My trips before paying again.",
} as const;

export const RELEASE_FAILED = "We couldn't let the room go. Please try again.";

export const EXPIRED = {
  title: "Your hold on this room ended.",
  help: "You weren't charged.",
} as const;

/** 010 section 6.8's message for each failure reason (011 R14). */
export const FAILURE_MESSAGES: Record<string, string> = {
  card_declined: "The card was declined.",
  insufficient_funds: "The card has insufficient funds.",
  invalid_payment_method: "This payment method is not accepted.",
  provider_unavailable:
    "The payment could not be completed. No money was taken.",
};

export type ReserveState = { n: number; error?: string };
export const INITIAL_RESERVE: ReserveState = { n: 0 };

/** The pay form's state (R11, R12): `key` is the next attempt's idempotency key. */
export type PayState = {
  n: number;
  key: string;
  /** The card of the last attempt, still chosen after a retryable failure (R12). */
  paymentMethod?: string;
  /** The API's 402 message, shown under the choices. */
  declined?: string;
  error?: "lostTouch" | "tooManyBookings";
  expired?: boolean;
  notFound?: boolean;
};

export type ReleaseState = { n: number; error?: string; notFound?: boolean };
export const INITIAL_RELEASE: ReleaseState = { n: 0 };

/** R14's refund line for a cancelled booking; null when there is nothing to say. */
export function refundLine(b: Pick<Booking, "refund" | "totalPrice">) {
  if (b.refund === null)
    return b.totalPrice === "0.00"
      ? null
      : "No refund: this room didn't have free cancellation.";
  return b.refund.status === "pending"
    ? `Your refund of ${formatTHB(b.refund.amount)} is on its way.`
    : `Refunded ${formatTHB(b.refund.amount)}.`;
}

export const CANCEL = {
  closed: "Check-in day has come, so this booking can't be cancelled.",
  failed: "We couldn't cancel this booking. Please try again.",
} as const;

export type CancelState = { n: number; error?: string; notFound?: boolean };
export const INITIAL_CANCEL: CancelState = { n: 0 };
