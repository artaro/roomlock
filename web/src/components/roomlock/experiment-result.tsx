import { TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";

import { Badge } from "@/components/ui/badge";
import { Card } from "@/components/ui/card";
import type { ExperimentResult as Result } from "@/fixtures/types";
import {
  differenceLabel,
  hasVerdict,
  headline,
  isBorderline,
  pValueLabel,
  rateLabel,
  splitLooksWrong,
} from "@/lib/experiment-result";

import { count } from "./experiment-facts";

/** Where the focus goes when Stop, and its button, are gone. */
export const RESULT_HEADING = "result";

/**
 * What an experiment says: one headline, and the numbers behind it only once
 * the API gives them (spec 016 R15 to R17).
 */
export function ExperimentResult({ result: r }: { result: Result }) {
  const { title, help } = headline(r);
  const { experiment: e, test } = r;
  const borderline = test !== null && isBorderline(r.verdict, test);
  return (
    <Card className="space-y-4 p-4 sm:p-6">
      <div className="space-y-2">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <h2
            id={RESULT_HEADING}
            tabIndex={-1}
            className="text-xl font-bold outline-none"
          >
            {title}
          </h2>
          {borderline && <Badge variant="urgency">Borderline</Badge>}
        </div>
        {borderline && (
          <p>
            The p-value and the interval disagree, so this is a hint and not
            proof.
          </p>
        )}
        {help && <p className="text-muted-foreground">{help}</p>}
        {e.simulated && (
          <p>
            These visitors are invented. This tests the method and says nothing
            about Roomlock&apos;s guests.
          </p>
        )}
        {hasVerdict(r.verdict) && e.stoppedAt === null && (
          <p>
            Visitors still see both variants. Stop it when you have decided.
          </p>
        )}
      </div>
      {splitLooksWrong(r) && (
        <p className="text-destructive flex gap-2">
          <TriangleAlert className="mt-1 size-4 shrink-0" aria-hidden />
          The split looks wrong. Check for a bug that loses visitors.
        </p>
      )}
      <div className="grid gap-4 sm:grid-cols-2">
        {(["control", "treatment"] as const).map((v) => (
          <section key={v} className="space-y-1">
            <h3 className="font-bold">
              {v === "control" ? "Control" : "Treatment"}
            </h3>
            {test && (
              <>
                <p className="font-display text-2xl font-extrabold">
                  {rateLabel(test[v].rate)}
                </p>
                <p>
                  {count(test[v].booked)} of the first {count(test[v].visitors)}{" "}
                  booked
                </p>
              </>
            )}
            <p className="text-muted-foreground text-sm">
              {count(r.visitors[v])}{" "}
              {r.visitors[v] === 1 ? "visitor" : "visitors"},{" "}
              {count(e.plannedVisitors[v])} planned
            </p>
          </section>
        ))}
      </div>
      {test ? (
        <>
          <dl className="space-y-3">
            <Fact name="Difference">{differenceLabel(test)}</Fact>
            <Fact name="P-value">{pValueLabel(test.pValue)}</Fact>
          </dl>
          {test.low === null || test.high === null ? (
            <p>No interval: nobody booked, or everybody did.</p>
          ) : (
            <IntervalChart
              low={test.low}
              difference={test.difference}
              high={test.high}
            />
          )}
        </>
      ) : (
        <p>Booked, both variants together: {count(r.booked)}</p>
      )}
    </Card>
  );
}

function Fact({ name, children }: { name: string; children: ReactNode }) {
  return (
    <div>
      <dt className="text-muted-foreground text-sm">{name}</dt>
      <dd className="font-medium">{children}</dd>
    </div>
  );
}

/**
 * The interval against a line at 0, which is always in the middle. Screen
 * readers skip it: the text above has the same numbers.
 */
function IntervalChart({
  low,
  difference,
  high,
}: {
  low: number;
  difference: number;
  high: number;
}) {
  const reach = Math.max(Math.abs(low), Math.abs(high)) * 1.1;
  const x = (v: number) => `${50 + (v / reach) * 50}%`;
  return (
    <div aria-hidden data-slot="interval-chart" className="text-sm">
      <svg className="h-10 w-full" role="presentation">
        <line x1="50%" x2="50%" y1="0" y2="100%" className="stroke-input" />
        <line
          x1={x(low)}
          x2={x(high)}
          y1="50%"
          y2="50%"
          strokeWidth="2"
          className="stroke-primary"
        />
        {[low, high].map((v) => (
          <line
            key={v}
            x1={x(v)}
            x2={x(v)}
            y1="14"
            y2="26"
            strokeWidth="2"
            className="stroke-primary"
          />
        ))}
        <circle
          cx={x(difference)}
          cy="50%"
          r="5"
          strokeWidth="2"
          className="fill-primary stroke-card"
        />
      </svg>
      <div className="text-muted-foreground grid grid-cols-[1fr_auto_1fr]">
        <span>Treatment worse</span>
        <span>0</span>
        <span className="text-right">Treatment better</span>
      </div>
    </div>
  );
}
