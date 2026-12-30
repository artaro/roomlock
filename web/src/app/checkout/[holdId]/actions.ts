"use server";
import { redirect } from "next/navigation";

import { bookingsApi, payForHold } from "@/lib/api/bookings";
import { readSession, readVisitor } from "@/lib/api/session";
import {
  readPayFields,
  readReleaseFields,
  stayHref,
} from "@/lib/booking-fields";
import {
  FAILURE_MESSAGES,
  type PayState,
  RELEASE_FAILED,
  type ReleaseState,
} from "@/lib/booking-messages";
import { loginHref } from "@/lib/safe-next";

// Pay and "Let this room go" (spec 011 R11 to R13). Both are public POST
// endpoints, so every field is checked before the API is called (R17).

const nextN = (prev: { n?: unknown }) =>
  (Number.isInteger(prev?.n) ? (prev.n as number) : 0) + 1;

export async function payAction(
  prev: PayState,
  form: FormData
): Promise<PayState> {
  const n = nextN(prev);
  const f = readPayFields(form);
  // A bad field never reaches the API; the message never claims a failure (R12).
  if (!f)
    return {
      n,
      key: typeof prev?.key === "string" ? prev.key : "",
      error: "lostTouch",
    };
  const checkout = `/checkout/${f.holdId}`;
  const session = await readSession();
  if (!session) redirect(loginHref(checkout));

  const out = await payForHold(
    f.holdId,
    f.paymentMethod,
    f.key,
    session,
    await readVisitor()
  );
  // Same key unless the bank said no: a retry of this attempt must not pay twice.
  // The card stays chosen too: the same key with another card is a conflict (010 R7).
  const same = { n, key: f.key, paymentMethod: f.paymentMethod };
  switch (out.kind) {
    case "ok":
      redirect(`/trips/${out.data.data.id}`);
    // falls through: redirect() throws
    case "unauthorized":
      redirect(loginHref(checkout));
    // falls through: redirect() throws
    case "declined":
      // A declined key replays as declined (010 R7), so a new attempt needs a new key.
      return {
        n,
        key: crypto.randomUUID(),
        paymentMethod: f.paymentMethod,
        declined: out.message || FAILURE_MESSAGES.card_declined,
      };
    case "not_found":
      return { ...same, notFound: true };
    case "conflict":
      if (out.code === "hold_booked") redirect(checkout);
      if (out.code === "hold_not_active") return { ...same, expired: true };
      if (out.code === "too_many_bookings")
        return { ...same, error: "tooManyBookings" };
      break;
  }
  return { ...same, error: "lostTouch" };
}

export async function releaseAction(
  prev: ReleaseState,
  form: FormData
): Promise<ReleaseState> {
  const n = nextN(prev);
  const f = readReleaseFields(form);
  if (!f) return { n, error: RELEASE_FAILED };
  const checkout = `/checkout/${f.holdId}`;
  const session = await readSession();
  if (!session) redirect(loginHref(checkout));

  const out = await bookingsApi.releaseHold(f.holdId, { session });
  if (
    out.kind === "ok" ||
    (out.kind === "conflict" && out.code === "hold_not_active")
  )
    redirect(stayHref(f.hotelId, f));
  if (out.kind === "conflict" && out.code === "hold_booked") redirect(checkout);
  if (out.kind === "unauthorized") redirect(loginHref(checkout));
  if (out.kind === "not_found") return { n, notFound: true };
  return { n, error: RELEASE_FAILED };
}
