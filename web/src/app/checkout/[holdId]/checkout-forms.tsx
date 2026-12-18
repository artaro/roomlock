"use client";
import Link from "next/link";
import { useActionState, useEffect, useState } from "react";

import { HoldEnded, HoldNotFound } from "@/components/roomlock/hold-states";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { PAYMENT_METHODS } from "@/lib/booking-fields";
import { INITIAL_RELEASE, PAY, type PayState } from "@/lib/booking-messages";
import { announcementFor, clockLabel, timeLeft } from "@/lib/countdown";
import { formatTHB } from "@/lib/money";

import { payAction, releaseAction } from "./actions";

/** Time left on the hold by the browser's elapsed time only (R10). */
function useCountdown(remainingMs: number, stopped: boolean) {
  const [left, setLeft] = useState(remainingMs);
  const [said, setSaid] = useState("");
  useEffect(() => {
    // The hold ended on the server: nothing left to count or announce.
    if (stopped) return;
    const start = performance.now();
    let before = remainingMs;
    const id = setInterval(() => {
      const now = timeLeft(remainingMs, performance.now() - start);
      const a = announcementFor(before, now);
      if (a) setSaid(a);
      before = now;
      setLeft(now);
      if (now <= 0) clearInterval(id);
    }, 250);
    return () => clearInterval(id);
  }, [remainingMs, stopped]);
  return { left, said };
}

const ERROR = "text-destructive text-sm";

/** Why the last payment attempt didn't go through, under the choices (R11, R12). */
function PayError({ state }: { state: PayState }) {
  if (state.declined)
    return (
      <p id="pay-error" role="alert" className={ERROR}>
        {state.declined}
      </p>
    );
  if (state.error === "tooManyBookings")
    return (
      <p id="pay-error" role="alert" className={ERROR}>
        {PAY.tooManyBookings}
      </p>
    );
  if (state.error === "lostTouch")
    // R12: never says the payment failed, and points to where the answer will be.
    return (
      <p id="pay-error" role="alert" className={ERROR}>
        We lost touch with the payment service, so we don&apos;t know yet if you
        paid. Check{" "}
        <Link
          href="/trips"
          className="text-primary font-medium underline underline-offset-4"
        >
          My trips
        </Link>{" "}
        before paying again.
      </p>
    );
  return null;
}

export type CheckoutHold = {
  holdId: number;
  hotelId: number;
  checkIn: string;
  checkOut: string;
  guests: number;
  totalPrice: string;
};

/**
 * The live part of an active hold's checkout (spec 011 R10 to R13): the
 * countdown, the test-card payment form and "Let this room go". At 0 the
 * form is swapped for the expired content without asking the server.
 */
export function CheckoutForms({
  hold,
  remainingMs,
  payKey,
  hotelHref,
}: {
  hold: CheckoutHold;
  remainingMs: number;
  payKey: string;
  hotelHref: string;
}) {
  const [pay, payWith, paying] = useActionState(payAction, {
    n: 0,
    key: payKey,
  } satisfies PayState);
  const [release, letGo, releasing] = useActionState(
    releaseAction,
    INITIAL_RELEASE
  );
  const ended = Boolean(pay.expired || pay.notFound || release.notFound);
  const { left, said } = useCountdown(remainingMs, ended);
  const busy = paying || releasing;

  // At 0 the browser only knows the time is up, not whether a payment went
  // through: while one is in flight or its answer was lost, it must never
  // say "You weren't charged" (R12). Only the API's hold_not_active proves it.
  const timeUp = left <= 0;
  const unsure = paying || pay.error === "lostTouch";
  let body;
  if (pay.notFound || release.notFound) body = <HoldNotFound />;
  else if (pay.expired || (timeUp && !unsure))
    body = <HoldEnded hotelHref={hotelHref} />;
  else if (timeUp && !paying)
    body = (
      <div className="space-y-2">
        <h2 className="text-lg font-semibold">The time to pay is up.</h2>
        <PayError state={pay} />
      </div>
    );
  else
    body = (
      <div className="space-y-6">
        <p className="text-sm">
          We&apos;re holding this room for you for{" "}
          <span
            role="timer"
            className="font-display text-base font-extrabold tabular-nums"
          >
            {clockLabel(left)}
          </span>
          .
        </p>
        <form action={payWith} className="space-y-4">
          <input type="hidden" name="holdId" value={hold.holdId} />
          <input type="hidden" name="idempotencyKey" value={pay.key} />
          <fieldset
            className="space-y-2"
            aria-describedby={
              pay.declined || pay.error ? "pay-error" : undefined
            }
          >
            <legend className="mb-2 text-sm">
              Roomlock is a demo. No real card is used: choose how the test bank
              should answer.
            </legend>
            {PAYMENT_METHODS.map((m) => (
              <label
                key={`${m.token}-${pay.n}`}
                className="hover:bg-accent flex min-h-10 cursor-pointer items-center gap-3 rounded-md border px-3 text-sm"
              >
                <input
                  type="radio"
                  name="paymentMethod"
                  value={m.token}
                  defaultChecked={
                    m.token === (pay.paymentMethod ?? "pm_card_ok")
                  }
                  className="accent-primary size-6 shrink-0"
                />
                {m.label}
              </label>
            ))}
            <PayError state={pay} />
          </fieldset>
          <Button type="submit" size="lg" className="w-full" disabled={busy}>
            {paying ? "Paying…" : `Pay ${formatTHB(hold.totalPrice)}`}
          </Button>
        </form>
        <form action={letGo} className="space-y-2 text-center">
          <input type="hidden" name="holdId" value={hold.holdId} />
          <input type="hidden" name="hotelId" value={hold.hotelId} />
          <input type="hidden" name="checkIn" value={hold.checkIn} />
          <input type="hidden" name="checkOut" value={hold.checkOut} />
          <input type="hidden" name="guests" value={hold.guests} />
          <Button type="submit" variant="ghost" disabled={busy}>
            {releasing ? "Letting it go…" : "Let this room go"}
          </Button>
          {release.error && (
            <Alert variant="destructive" className="text-left">
              {release.error}
            </Alert>
          )}
        </form>
      </div>
    );
  return (
    <>
      {/* Announces only R10's three moments, never every second. */}
      <div aria-live="polite" className="sr-only">
        {timeUp && unsure ? "" : said}
      </div>
      {body}
    </>
  );
}
