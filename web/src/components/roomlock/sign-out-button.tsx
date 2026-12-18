"use client";
import { useActionState } from "react";

import { signOutAction } from "@/app/account-actions";
import { Button } from "@/components/ui/button";

/** "Sign out" (spec 011 R6). On failure the session stays, and the header says so. */
export function SignOutButton() {
  const [state, action, pending] = useActionState(signOutAction, {
    failed: false,
  });
  return (
    <form action={action} className="contents">
      <Button type="submit" variant="ghost" size="sm" disabled={pending}>
        {pending ? "Signing out…" : "Sign out"}
      </Button>
      {state.failed && (
        <p
          role="alert"
          className="text-destructive basis-full text-right text-sm"
        >
          We couldn&apos;t sign you out. Please try again.
        </p>
      )}
    </form>
  );
}
