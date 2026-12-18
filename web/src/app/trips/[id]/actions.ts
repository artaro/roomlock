"use server";
import { redirect } from "next/navigation";

import { cancelTrip } from "@/lib/api/bookings";
import { readSession } from "@/lib/api/session";
import { CANCEL, type CancelState } from "@/lib/booking-messages";
import { one } from "@/lib/form-fields";
import { isId } from "@/lib/ids";
import { loginHref } from "@/lib/safe-next";

/**
 * Cancel a booking (spec 011 R15). A public POST endpoint, so the id is
 * checked first (R17). The page shows the booking as cancelled only after
 * the API's 200, by rendering it again from the server.
 */
export async function cancelAction(
  prev: CancelState,
  form: FormData
): Promise<CancelState> {
  const n = (Number.isInteger(prev?.n) ? prev.n : 0) + 1;
  const id = one(form, "bookingId", isId);
  if (!id) return { n, error: CANCEL.failed };
  const trip = `/trips/${id}`;
  const session = await readSession();
  if (!session) redirect(loginHref(trip));

  const out = await cancelTrip(id, session);
  if (out.kind === "ok") redirect(trip);
  if (out.kind === "unauthorized") redirect(loginHref(trip));
  if (out.kind === "not_found") return { n, notFound: true };
  if (out.kind === "conflict" && out.code === "cancellation_closed")
    return { n, error: CANCEL.closed };
  // Pending or failed: the page shows why, so render it again (R15).
  if (out.kind === "conflict" && out.code === "booking_not_cancellable")
    redirect(trip);
  return { n, error: CANCEL.failed };
}
