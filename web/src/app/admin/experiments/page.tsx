import { FlaskConical, ServerCrash } from "lucide-react";
import type { Metadata } from "next";
import Link from "next/link";
import { redirect } from "next/navigation";

import { AccountArea } from "@/components/roomlock/account-area";
import { AdminsOnly } from "@/components/roomlock/admins-only";
import { ExperimentBadges } from "@/components/roomlock/experiment-badges";
import { ExperimentFacts } from "@/components/roomlock/experiment-facts";
import { SiteHeader } from "@/components/roomlock/site-header";
import { ErrorState } from "@/components/roomlock/states";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Separator } from "@/components/ui/separator";
import type { Experiment } from "@/fixtures/types";
import { experimentsApi } from "@/lib/api/experiments";
import { readSession } from "@/lib/api/session";
import { loginHref } from "@/lib/safe-next";

import { ExperimentForm } from "./experiment-form";

export const metadata: Metadata = {
  title: "Experiments · Roomlock",
  robots: { index: false },
};

const HERE = "/admin/experiments";

/** Every experiment, and the form that starts one (spec 016 R10 to R13). Never cached. */
export default async function ExperimentsPage() {
  const session = await readSession();
  if (!session) redirect(loginHref(HERE));
  const list = await experimentsApi.listExperiments({ session });
  if (list.kind === "unauthorized") redirect(loginHref(HERE));
  return (
    <>
      <SiteHeader homeHref="/" account={<AccountArea here={HERE} />} />
      <main className="mx-auto max-w-2xl space-y-6 px-4 py-6">
        {list.kind === "forbidden" ? (
          <AdminsOnly />
        ) : (
          <>
            <h1 className="font-display text-2xl font-extrabold">
              Experiments
            </h1>
            {list.kind === "ok" ? (
              <>
                <ExperimentList experiments={list.data.data} />
                <ExperimentForm />
              </>
            ) : (
              <ErrorState
                icon={ServerCrash}
                title="We couldn't load the experiments"
                help="Something went wrong on our side."
                action={
                  <Button asChild>
                    {/* Not a Link: right after signing in, Next.js can answer it from its cache. */}
                    {/* eslint-disable-next-line @next/next/no-html-link-for-pages */}
                    <a href={HERE}>Try again</a>
                  </Button>
                }
              />
            )}
          </>
        )}
      </main>
    </>
  );
}

function ExperimentList({ experiments }: { experiments: Experiment[] }) {
  if (experiments.length === 0)
    return (
      <Card className="flex items-center gap-3 px-4 py-4">
        <FlaskConical className="text-muted-foreground size-5" aria-hidden />
        <p>No experiments yet</p>
      </Card>
    );
  return (
    <Card className="px-4 py-0">
      {/* In the API's order: the last created first (R11). */}
      <ul>
        {experiments.map((e, i) => (
          <li key={e.key}>
            {i > 0 && <Separator />}
            <div className="space-y-1 py-4">
              {/* The badges sit next to the description they belong to. */}
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                <Link
                  href={`${HERE}/${e.key}`}
                  className="font-display text-primary focus-visible:ring-ring min-w-0 rounded-sm font-bold break-words outline-none hover:underline focus-visible:ring-[3px]"
                >
                  {e.description}
                </Link>
                <ExperimentBadges experiment={e} />
              </div>
              <ExperimentFacts experiment={e} />
            </div>
          </li>
        ))}
      </ul>
    </Card>
  );
}
