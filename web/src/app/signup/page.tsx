import type { Metadata } from "next";
import { redirect } from "next/navigation";

import { AuthForm } from "@/components/roomlock/auth-form";
import { SiteHeader } from "@/components/roomlock/site-header";
import { getMe } from "@/lib/api/account";
import { readSession } from "@/lib/api/session";
import { safeNext } from "@/lib/safe-next";
import type { RawParams } from "@/lib/search-url";

export const metadata: Metadata = {
  title: "Create an account · Roomlock",
  robots: { index: false },
};

/**
 * Create an account (spec 011 R3, R5, R7). Rendered per request, so it is
 * never cached (R18). A visitor who is already signed in goes straight on.
 */
export default async function Page({
  searchParams,
}: {
  searchParams: Promise<RawParams>;
}) {
  const next = safeNext((await searchParams).next);
  const session = await readSession();
  if (session && (await getMe(session)).kind === "ok") redirect(next);
  return (
    <>
      <SiteHeader homeHref="/" />
      <main className="mx-auto max-w-6xl px-4 py-10 sm:py-16">
        <AuthForm mode="signup" next={next} />
      </main>
    </>
  );
}
