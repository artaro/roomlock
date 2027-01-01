"use client";
import Link from "next/link";
import { useActionState } from "react";

import { logInAction, signUpAction } from "@/app/account-actions";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { INITIAL_AUTH } from "@/lib/auth-state";

const COPY = {
  login: {
    title: "Sign in",
    button: "Sign in",
    pending: "Signing in…",
    autocomplete: "current-password",
    other: {
      text: "New to Roomlock?",
      link: "Create an account",
      path: "/signup",
    },
  },
  signup: {
    title: "Create an account",
    button: "Create account",
    pending: "Creating account…",
    autocomplete: "new-password",
    other: {
      text: "Already have an account?",
      link: "Sign in",
      path: "/login",
    },
  },
} as const;

const withNext = (path: string, next: string) =>
  next === "/" ? path : `${path}?next=${encodeURIComponent(next)}`;

/** The sign-in and sign-up form (spec 011 R3, R4). The API decides what is valid. */
export function AuthForm({
  mode,
  next,
}: {
  mode: "login" | "signup";
  next: string;
}) {
  const copy = COPY[mode];
  const [state, action, pending] = useActionState(
    mode === "login" ? logInAction : signUpAction,
    INITIAL_AUTH
  );
  const { fieldErrors } = state;
  return (
    <div className="bg-card mx-auto w-full max-w-sm space-y-6 rounded-xl border p-6">
      <h1 className="font-display text-2xl font-extrabold">{copy.title}</h1>
      {state.formError && (
        <Alert variant="destructive">{state.formError}</Alert>
      )}
      <form action={action} noValidate className="space-y-4">
        <input type="hidden" name="next" value={next} />
        <div className="space-y-2">
          <Label htmlFor="email">Email</Label>
          <Input
            key={`email-${state.n}`}
            id="email"
            name="email"
            type="email"
            autoComplete="email"
            defaultValue={state.email}
            aria-invalid={fieldErrors.email ? true : undefined}
            aria-describedby={
              [
                mode === "signup" ? "email-hint" : "",
                fieldErrors.email ? "email-error" : "",
              ]
                .filter(Boolean)
                .join(" ") || undefined
            }
          />
          {mode === "signup" && (
            <p id="email-hint" className="text-muted-foreground text-sm">
              Use a made-up email. We never send real ones.
            </p>
          )}
          {fieldErrors.email && (
            <p id="email-error" className="text-destructive text-sm">
              {fieldErrors.email}{" "}
              {state.conflict && (
                <Link
                  href={withNext("/login", next)}
                  className="text-primary font-medium underline underline-offset-4"
                >
                  Sign in instead
                </Link>
              )}
            </p>
          )}
        </div>
        <div className="space-y-2">
          <Label htmlFor="password">Password</Label>
          <Input
            key={`password-${state.n}`}
            id="password"
            name="password"
            type="password"
            autoComplete={copy.autocomplete}
            aria-invalid={fieldErrors.password ? true : undefined}
            aria-describedby={
              [
                mode === "signup" ? "password-hint" : "",
                fieldErrors.password ? "password-error" : "",
              ]
                .filter(Boolean)
                .join(" ") || undefined
            }
          />
          {mode === "signup" && (
            <p id="password-hint" className="text-muted-foreground text-sm">
              At least 12 characters
            </p>
          )}
          {fieldErrors.password && (
            <p id="password-error" className="text-destructive text-sm">
              {fieldErrors.password}
            </p>
          )}
        </div>
        <Button type="submit" className="w-full" disabled={pending}>
          {pending ? copy.pending : copy.button}
        </Button>
      </form>
      <p className="text-muted-foreground text-sm">
        {copy.other.text}{" "}
        <Link
          href={withNext(copy.other.path, next)}
          className="text-primary font-medium underline-offset-4 hover:underline"
        >
          {copy.other.link}
        </Link>
      </p>
    </div>
  );
}
