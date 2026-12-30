import { SearchX, ServerCrash } from "lucide-react";
import type { Metadata } from "next";
import Link from "next/link";
import { notFound, redirect } from "next/navigation";

import { AccountArea } from "@/components/roomlock/account-area";
import { AdminsOnly } from "@/components/roomlock/admins-only";
import { ExperimentBadges } from "@/components/roomlock/experiment-badges";
import { ExperimentFacts } from "@/components/roomlock/experiment-facts";
import {
  ExperimentResult,
  RESULT_HEADING,
} from "@/components/roomlock/experiment-result";
import { SiteHeader } from "@/components/roomlock/site-header";
import { EmptyState, ErrorState } from "@/components/roomlock/states";
import { Button } from "@/components/ui/button";
import { experimentsApi } from "@/lib/api/experiments";
import { readSession } from "@/lib/api/session";
import { hasVerdict } from "@/lib/experiment-result";
import { EXPERIMENT_KEY } from "@/lib/experiments";
import { loginHref } from "@/lib/safe-next";

import { StopDialog } from "./stop-dialog";

export const metadata: Metadata = {
  title: "Experiment · Roomlock",
  robots: { index: false },
};

type Props = { params: Promise<{ key: string }> };

/** One experiment with its result and Stop (spec 016 R10, R14 to R17). Never cached. */
export default async function ExperimentPage({ params }: Props) {
  const { key } = await params;
  if (!EXPERIMENT_KEY.test(key)) notFound();
  const here = `/admin/experiments/${key}`;
  const session = await readSession();
  if (!session) redirect(loginHref(here));
  return (
    <>
      <SiteHeader homeHref="/" account={<AccountArea here={here} />} />
      <main className="mx-auto max-w-2xl space-y-6 px-4 py-6">
        <ExperimentDetails experimentKey={key} here={here} session={session} />
      </main>
    </>
  );
}

async function ExperimentDetails({
  experimentKey,
  here,
  session,
}: {
  experimentKey: string;
  here: string;
  session: string;
}) {
  const got = await experimentsApi.getExperimentResults(experimentKey, {
    session,
  });
  if (got.kind === "unauthorized") redirect(loginHref(here));
  if (got.kind === "forbidden") return <AdminsOnly />;
  if (got.kind === "not_found")
    return (
      <EmptyState
        icon={SearchX}
        level={1}
        title="We couldn't find this experiment"
        help="The link may be wrong."
        action={
          <Button variant="outline" asChild>
            <Link href="/admin/experiments">Go to Experiments</Link>
          </Button>
        }
      />
    );
  if (got.kind !== "ok")
    return (
      <>
        <h1 className="sr-only">Experiment</h1>
        <ErrorState
          icon={ServerCrash}
          title="We couldn't load this experiment"
          help="Something went wrong on our side."
          action={
            <Button asChild>
              <a href={here}>Try again</a>
            </Button>
          }
        />
      </>
    );
  const { experiment } = got.data.data;
  return (
    <>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <h1 className="font-display min-w-0 text-2xl font-extrabold break-words">
          {experiment.description}
        </h1>
        <ExperimentBadges experiment={experiment} />
      </div>
      <ExperimentFacts experiment={experiment} plan={false} />
      <ExperimentResult result={got.data.data} />
      {experiment.stoppedAt === null && (
        <StopDialog
          experimentKey={experimentKey}
          hasVerdict={hasVerdict(got.data.data.verdict)}
          focusAfter={RESULT_HEADING}
        />
      )}
    </>
  );
}
