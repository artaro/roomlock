import type { Experiment } from "@/fixtures/types";
import { dayLabelOf } from "@/lib/dates";

export const count = (n: number) => n.toLocaleString("en-US");

/**
 * An experiment's key, start day in UTC and planned visitors (spec 016 R11).
 * Its own page has the plan beside each variant's visitors instead (R15).
 */
export function ExperimentFacts({
  experiment: e,
  plan = true,
}: {
  experiment: Experiment;
  plan?: boolean;
}) {
  // Formatted on the server, so only text reaches the browser (P8).
  const started = dayLabelOf(new Date(e.startedAt).toISOString().slice(0, 10));
  return (
    <div className="text-muted-foreground space-y-1 text-sm">
      <p className="font-mono break-all">{e.key}</p>
      <p>Started {started} (UTC)</p>
      {plan && (
        <p>
          Planned visitors: {count(e.plannedVisitors.control)} control,{" "}
          {count(e.plannedVisitors.treatment)} treatment
        </p>
      )}
    </div>
  );
}
