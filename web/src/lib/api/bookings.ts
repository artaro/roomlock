import "server-only";

import { makeApi, type Outcome } from "./client";

// Holds and bookings for the pages and actions of spec 011.
export const bookingsApi = makeApi();

/**
 * Payment and cancel can take the API's own 5-second provider timeout plus
 * SQL (010 R6, R12), so they get 10 s instead of API_TIMEOUT_MS (011 R12).
 */
export const PAYMENT_TIMEOUT_MS = 10_000;

/**
 * Runs a call that is safe to repeat (same idempotency key and body, or an
 * idempotent cancel) and repeats it once, at once, when this server got no
 * answer: a timeout, a network error or a 500 (R12, R15). A replay can't
 * charge twice, so the retry turns "we don't know" into an answer.
 */
export async function withOneRetry<T>(
  run: () => Promise<Outcome<T>>
): Promise<Outcome<T>> {
  const first = await run();
  return first.kind === "error" ? run() : first;
}

/**
 * POST /bookings for the pay action (R11, R12): 10 s, one same-key retry. Both
 * tries carry the visitor's ID, if there is one (016 R7).
 */
export function payForHold(
  holdId: string,
  paymentMethod: string,
  key: string,
  session: string,
  visitor?: string,
  api: Pick<ReturnType<typeof makeApi>, "createBooking"> = bookingsApi
) {
  return withOneRetry(() =>
    api.createBooking(
      { holdId: Number(holdId), paymentMethod },
      key,
      { session, timeoutMs: PAYMENT_TIMEOUT_MS },
      visitor
    )
  );
}

/**
 * POST /bookings/{id}/cancel for the cancel action (R15): 10 s and one
 * retry, since cancelling twice is harmless (010 R12).
 */
export function cancelTrip(
  id: string,
  session: string,
  api: Pick<ReturnType<typeof makeApi>, "cancelBooking"> = bookingsApi
) {
  return withOneRetry(() =>
    api.cancelBooking(id, { session, timeoutMs: PAYMENT_TIMEOUT_MS })
  );
}
