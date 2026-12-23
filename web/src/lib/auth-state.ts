// What the sign-in and sign-up actions hand back to their form (spec 011
// R3, R4). `n` counts submits, so the form re-mounts its fields: the email
// keeps what was typed and the password is emptied.
export type AuthState = {
  n: number;
  email: string;
  formError?: string;
  fieldErrors: { email?: string; password?: string };
  /** Sign-up's 409: show "Sign in instead" under the email. */
  conflict?: boolean;
};

export const INITIAL_AUTH: AuthState = { n: 0, email: "", fieldErrors: {} };

export const GENERIC_ERROR =
  "Something went wrong on our side. Please try again.";
export const WRONG_CREDENTIALS = "Email or password is wrong.";
export const TOO_MANY_ATTEMPTS =
  "Too many attempts from your network. Wait a few minutes, then try again.";
export const EMAIL_TAKEN = "An account with this email already exists.";

export type SignOutState = { failed: boolean };
