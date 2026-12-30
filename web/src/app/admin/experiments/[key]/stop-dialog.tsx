"use client";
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
import { INITIAL_STOP } from "@/lib/experiment-result";

import { stopAction } from "./actions";

/**
 * "Stop" and its confirmation (spec 016 R14). The dialog stays open until the
 * API answers; on success the action renders the page again, without this button.
 */
export function StopDialog({
  experimentKey,
  hasVerdict,
  focusAfter,
}: {
  experimentKey: string;
  hasVerdict: boolean;
  /** The id of what gets the focus once the button is gone. */
  focusAfter: string;
}) {
  const [open, setOpen] = useState(false);
  const [state, action, pending] = useActionState(stopAction, INITIAL_STOP);
  // The answers from before the dialog was opened: their error is old.
  const [seen, setSeen] = useState(0);
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (pending) return;
        setOpen(o);
        setSeen(state.n);
      }}
    >
      <DialogTrigger asChild>
        <Button variant="outline">Stop</Button>
      </DialogTrigger>
      <DialogContent
        onCloseAutoFocus={(e) => {
          const next = document.getElementById(focusAfter);
          if (!open || !next) return; // closed by hand: back to the button
          e.preventDefault();
          next.focus();
        }}
      >
        <DialogTitle>Stop this experiment?</DialogTitle>
        <DialogDescription>
          {hasVerdict
            ? "The result stays. Everyone sees the control again."
            : "You won't get a result, now or later."}
        </DialogDescription>
        {state.error && state.n > seen && (
          <Alert variant="destructive">{state.error}</Alert>
        )}
        <form
          action={action}
          className="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end"
        >
          <input type="hidden" name="key" value={experimentKey} />
          <DialogClose asChild>
            <Button type="button" variant="outline" disabled={pending}>
              Keep it running
            </Button>
          </DialogClose>
          <Button type="submit" variant="destructive" disabled={pending}>
            {pending ? "Stopping…" : "Stop experiment"}
          </Button>
        </form>
      </DialogContent>
    </Dialog>
  );
}
