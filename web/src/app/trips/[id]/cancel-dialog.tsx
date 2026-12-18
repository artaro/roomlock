"use client";
import Link from "next/link";
import { useActionState, useState } from "react";

import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { INITIAL_CANCEL } from "@/lib/booking-messages";
import { formatTHB } from "@/lib/money";

import { cancelAction } from "./actions";

/**
 * "Cancel booking" and its confirmation (spec 011 R15). The dialog stays
 * open until the API answers; on success the action re-renders the page,
 * which no longer has this button.
 */
export function CancelDialog({
  bookingId,
  freeCancellation,
  totalPrice,
}: {
  bookingId: number;
  freeCancellation: boolean;
  totalPrice: string;
}) {
  const [open, setOpen] = useState(false);
  const [state, action, pending] = useActionState(cancelAction, INITIAL_CANCEL);
  return (
    <Dialog open={open} onOpenChange={(o) => !pending && setOpen(o)}>
      <DialogTrigger asChild>
        <Button variant="outline">Cancel booking</Button>
      </DialogTrigger>
      <DialogContent>
        <DialogTitle>Cancel this booking?</DialogTitle>
        <DialogDescription>
          {freeCancellation
            ? `You'll get ${formatTHB(totalPrice)} back.`
            : "You won't get money back for this room."}
        </DialogDescription>
        {state.error && <Alert variant="destructive">{state.error}</Alert>}
        {state.notFound && (
          <Alert variant="destructive">
            We couldn&apos;t find this trip.{" "}
            <Link href="/trips" className="underline underline-offset-4">
              Go to My trips
            </Link>
          </Alert>
        )}
        <form
          action={action}
          className="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end"
        >
          <input type="hidden" name="bookingId" value={bookingId} />
          <DialogClose asChild>
            <Button type="button" variant="outline" disabled={pending}>
              Keep booking
            </Button>
          </DialogClose>
          <Button type="submit" variant="destructive" disabled={pending}>
            {pending ? "Cancelling…" : "Cancel booking"}
          </Button>
        </form>
      </DialogContent>
    </Dialog>
  );
}
