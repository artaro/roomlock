"use server";
import { headers } from "next/headers";
import { redirect } from "next/navigation";

import { api } from "@/lib/api/account";
import { clearSession, readSession, relaySetCookie } from "@/lib/api/session";
import {
  type AuthState,
  EMAIL_TAKEN,
  GENERIC_ERROR,
  type SignOutState,
  TOO_MANY_ATTEMPTS,
  WRONG_CREDENTIALS,
} from "@/lib/auth-state";
import { one } from "@/lib/form-fields";
import { safeNext } from "@/lib/safe-next";

// Sign-up, sign-in and sign-out (spec 011 R2 to R6). Each is a public POST
// endpoint, so every field is checked before the API is called (R17).

const LABELS = { email: "Email", password: "Password" } as const;

async function authenticate(
  mode: "signUp" | "logIn",
  prev: AuthState,
  form: FormData
): Promise<AuthState> {
  const n = (Number.isInteger(prev?.n) ? prev.n : 0) + 1;
  const email = one(form, "email");
  const password = one(form, "password");
  // A missing or bad `next` never stops the action; it only means "/" (R17).
  const target = safeNext(form.getAll("next"));
  const failed = (s: Partial<AuthState>): AuthState => ({
    n,
    email: email ?? "",
    fieldErrors: {},
    ...s,
  });
  if (email === undefined || password === undefined)
    return failed({ formError: GENERIC_ERROR });

  let response: Response | undefined;
  const out = await api[mode](
    { email, password },
    // Sign-in replaces any session the browser still has (008 R6).
    {
      session: await readSession(),
      clientAddress: (await headers()).get("x-real-ip") ?? undefined,
      onResponse: (r) => (response = r),
    }
  );
  if (out.kind === "ok") {
    if (response && (await relaySetCookie(response))) redirect(target);
    return failed({ formError: GENERIC_ERROR });
  }
  if (
    out.kind === "invalid" &&
    (out.field === "email" || out.field === "password")
  )
    return failed({
      fieldErrors: { [out.field]: `${LABELS[out.field]} ${out.message}` },
    });
  if (out.kind === "rate_limited")
    return failed({ formError: TOO_MANY_ATTEMPTS });
  if (mode === "logIn" && out.kind === "unauthorized")
    return failed({ formError: WRONG_CREDENTIALS });
  if (mode === "signUp" && out.kind === "conflict")
    return failed({ fieldErrors: { email: EMAIL_TAKEN }, conflict: true });
  return failed({ formError: GENERIC_ERROR });
}

export async function signUpAction(prev: AuthState, form: FormData) {
  return authenticate("signUp", prev, form);
}

export async function logInAction(prev: AuthState, form: FormData) {
  return authenticate("logIn", prev, form);
}

/**
 * Signs out on the API first. Only its 204 deletes the browser's cookie: on
 * any failure the cookie stays and the header says so, because deleting only
 * the browser's copy would leave the session valid on the server (R6).
 */
export async function signOutAction(): Promise<SignOutState> {
  let response: Response | undefined;
  const out = await api.logOut({
    session: await readSession(),
    onResponse: (r) => (response = r),
  });
  if (out.kind !== "ok" || !response) return { failed: true };
  await clearSession(response);
  redirect("/");
}
