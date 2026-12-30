import Link from "next/link";

import { getMe } from "@/lib/api/account";
import { readSession } from "@/lib/api/session";
import { loginHref } from "@/lib/safe-next";

import { SignOutButton } from "./sign-out-button";

const LINK =
  "text-primary focus-visible:ring-ring inline-flex min-h-9 items-center rounded-sm px-1 text-sm font-semibold outline-none hover:underline focus-visible:ring-[3px]";

/**
 * The header's right side (spec 011 R6): "Sign in" for a visitor with no
 * usable session (no API call when there is no cookie), "My trips", the
 * email and "Sign out" for a signed-in one, and nothing when the API fails.
 * An admin also gets "Experiments" (spec 016 R10).
 */
export async function AccountArea({ here }: { here: string }) {
  const session = await readSession();
  const me = session ? await getMe(session) : { kind: "unauthorized" as const };
  if (me.kind === "unauthorized")
    return (
      <Link href={loginHref(here)} className={LINK}>
        Sign in
      </Link>
    );
  if (me.kind !== "ok") return null;
  return (
    <div className="flex flex-wrap items-center justify-end gap-x-2">
      {me.data.data.role === "admin" && (
        <Link href="/admin/experiments" className={LINK}>
          Experiments
        </Link>
      )}
      <Link href="/trips" className={LINK}>
        My trips
      </Link>
      <span
        className="text-muted-foreground hidden max-w-48 truncate text-sm sm:inline"
        title={me.data.data.email}
      >
        {me.data.data.email}
      </span>
      <SignOutButton />
    </div>
  );
}
