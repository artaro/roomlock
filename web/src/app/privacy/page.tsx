import type { Metadata } from "next";
import { headers } from "next/headers";

import { AccountArea } from "@/components/roomlock/account-area";
import { SiteHeader } from "@/components/roomlock/site-header";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { leftVisitors } from "@/lib/api/session";
import type { RawParams } from "@/lib/search-url";
import { type Consent, readConsent } from "@/lib/visitor";

export const metadata: Metadata = {
  title: "Privacy · Roomlock",
  robots: { index: false },
};

const KEPT: [what: string, howLong: string][] = [
  [
    "Your account: the email you typed, and your password in a form that nobody can read back",
    "Until the site closes",
  ],
  [
    "Your bookings, and the messages we would have emailed you about them",
    "Until the site closes",
  ],
  ["A cookie that keeps you signed in", "7 days, or until you sign out"],
  ["A cookie with your choice about being counted", "180 days"],
  [
    "If you allow it: a random ID in a cookie, which designs you saw with it, and whether you booked",
    "180 days. Then we cut the ID off from the rest",
  ],
  ["Encrypted backups of our database", "31 days"],
  ["The old database, after we had to restore a backup", "7 days"],
  [
    "Your internet address, to limit how often someone can try to sign in",
    "Only in memory, never stored",
  ],
];

/** What the visitor chose, and the button that changes it (6.6's table). */
function status(consent: Consent | undefined, hasId: boolean) {
  if (consent === "allow")
    return {
      text: "Your visits count in our design tests.",
      button: "Stop counting my visits",
      choice: "no",
    };
  if (hasId)
    return {
      text: "Your visits don't count, but our records still have your ID.",
      button: "Remove my ID",
      choice: "no",
    };
  return {
    text: "Your visits don't count in our design tests.",
    button: "Count my visits",
    choice: "allow",
  };
}

/** What Roomlock stores, and the visitor's choice (spec 017 R23). */
export default async function PrivacyPage({
  searchParams,
}: {
  searchParams: Promise<RawParams>;
}) {
  const consent = readConsent((await headers()).get("cookie") ?? "");
  const hasId = (await leftVisitors()).length > 0;
  const now = status(consent, hasId);
  const failed =
    (await searchParams).notice === "failed" && consent !== "allow" && hasId;
  return (
    <>
      <SiteHeader homeHref="/" account={<AccountArea here="/privacy" />} />
      <main className="mx-auto max-w-2xl space-y-8 px-4 py-6">
        <h1 className="font-display text-2xl font-extrabold">Privacy</h1>
        <section aria-labelledby="choice-heading" className="space-y-3">
          <h2 id="choice-heading" className="text-lg font-extrabold">
            Your choice
          </h2>
          {failed && (
            <Alert variant="destructive">
              We couldn&apos;t remove your ID. Please try again.
            </Alert>
          )}
          <Card className="flex flex-wrap items-center justify-between gap-4 p-4">
            <p className="min-w-0 flex-1 basis-60">{now.text}</p>
            <form action="/consent" method="post">
              <Button variant="outline" name="consent" value={now.choice}>
                {now.button}
              </Button>
            </form>
          </Card>
          <p className="text-muted-foreground text-sm">
            We sometimes show two designs, to see which one helps more visitors
            to book. The site works the same whatever you choose.
          </p>
        </section>
        <section aria-labelledby="kept-heading" className="space-y-3">
          <h2 id="kept-heading" className="text-lg font-extrabold">
            What we keep, and for how long
          </h2>
          <Card className="gap-0 px-4 py-0">
            <dl className="divide-y">
              {KEPT.map(([what, howLong]) => (
                <div key={what} className="space-y-1 py-3">
                  <dt>{what}</dt>
                  <dd className="text-muted-foreground text-sm">{howLong}</dd>
                </div>
              ))}
            </dl>
          </Card>
        </section>
        <section aria-labelledby="stop-heading" className="space-y-3">
          <h2 id="stop-heading" className="text-lg font-extrabold">
            When you stop being counted
          </h2>
          <p>
            We replace your ID in our records with a random one that nobody has,
            and delete your cookie. The records themselves stay, because a
            finished test must not change. They keep their time, so someone with
            our whole database could still compare it with the time of a
            booking.
          </p>
          <p>A backup keeps your old ID until it is deleted.</p>
        </section>
      </main>
    </>
  );
}
