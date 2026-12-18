"use client";
import { useActionState } from "react";

import { reserveAction } from "@/app/hotels/[id]/reserve-action";
import { Button } from "@/components/ui/button";
import { INITIAL_RESERVE } from "@/lib/booking-messages";

export type ReserveStay = {
  hotelId: number;
  checkIn: string;
  checkOut: string;
  guests: number;
};

/**
 * Reserve (spec 011 R8): a form whose key the server made for this row, so
 * a second submit before the page re-renders asks for the same hold. Errors
 * show next to the button and the row stays as it is.
 */
export function ReserveButton({
  roomTypeId,
  roomName,
  stay,
  idempotencyKey,
}: {
  roomTypeId: number;
  roomName: string;
  stay: ReserveStay;
  idempotencyKey: string;
}) {
  const [state, action, pending] = useActionState(
    reserveAction,
    INITIAL_RESERVE
  );
  const errorId = `reserve-error-${roomTypeId}`;
  return (
    // "contents": the button sits beside the price, and an error wraps onto its
    // own full-width line under both, so the price is never pushed (Art's rule).
    <form action={action} className="contents">
      <input type="hidden" name="hotelId" value={stay.hotelId} />
      <input type="hidden" name="roomTypeId" value={roomTypeId} />
      <input type="hidden" name="checkIn" value={stay.checkIn} />
      <input type="hidden" name="checkOut" value={stay.checkOut} />
      <input type="hidden" name="guests" value={stay.guests} />
      <input type="hidden" name="idempotencyKey" value={idempotencyKey} />
      <Button
        type="submit"
        disabled={pending}
        aria-label={pending ? `Reserving ${roomName}` : `Reserve ${roomName}`}
        aria-describedby={state.error ? errorId : undefined}
      >
        {pending ? "Reserving…" : "Reserve"}
      </Button>
      {state.error && (
        <p
          id={errorId}
          role="alert"
          className="text-destructive ml-auto basis-full text-right text-sm sm:max-w-72"
        >
          {state.error}
        </p>
      )}
    </form>
  );
}
