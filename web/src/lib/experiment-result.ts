import type { ExperimentResult } from "@/fixtures/types";

import { dayLabelOf } from "./dates";

// What the results page says (spec 016 section 6.4). Everything comes from the
// API's verdict and numbers: the page never decides who did better.

type Test = NonNullable<ExperimentResult["test"]>;
type Verdict = ExperimentResult["verdict"];

/** "14 Dec 2026, 04:27 UTC". Formatted on the server (P8). */
function utcMinute(time: string): string {
  const iso = new Date(time).toISOString();
  return `${dayLabelOf(iso.slice(0, 10))}, ${iso.slice(11, 16)} UTC`;
}

/** Whether the API has decided. A broken split counts: a stop keeps that too. */
export const hasVerdict = (v: Verdict) =>
  v !== "collecting" && v !== "stopped_early";

/** The one headline, and the line under it (R15, R17). */
export function headline(
  r: Pick<ExperimentResult, "verdict" | "resultAt"> & {
    experiment: Pick<ExperimentResult["experiment"], "simulated">;
  }
): { title: string; help?: string } {
  const said = says(r.verdict, r.resultAt);
  return r.experiment.simulated
    ? { ...said, title: `Simulated: ${said.title}` }
    : said;
}

function says(
  verdict: Verdict,
  resultAt: string | null
): { title: string; help?: string } {
  switch (verdict) {
    case "collecting":
      return resultAt === null
        ? {
            title: "No result yet",
            help: "We don't show which variant is ahead: stopping on a lucky day is how A/B tests go wrong.",
          }
        : {
            title: `Result on ${utcMinute(resultAt)}`,
            help: "Enough visitors have come. The last ones still have time to book.",
          };
    case "stopped_early":
      return {
        title: "Stopped before there was a result",
        help: "This experiment can't give one any more. Start another to get an answer.",
      };
    case "invalid_split":
      return {
        title: "No result: the split is broken",
        help: "One variant lost visitors, so its rate would mislead. Find the bug, then start again.",
      };
    case "treatment_better":
      return { title: "The treatment did better" };
    case "treatment_worse":
      return { title: "The treatment did worse" };
    case "no_clear_difference":
      return {
        title: "No clear difference",
        help: "This doesn't show that both are equal. This experiment can't tell them apart.",
      };
  }
}

/**
 * Whether the interval and the verdict disagree about 0 (R16). It reads the
 * API's numbers, not the rounded ones on the page.
 */
export function isBorderline(
  verdict: Verdict,
  { low, high }: Pick<Test, "low" | "high">
): boolean {
  if (low === null || high === null) return false;
  const includesZero = low <= 0 && high >= 0;
  return verdict === "no_clear_difference" ? !includesZero : includesZero;
}

/** While visitors come, a split this unlikely points to a bug. */
export const splitLooksWrong = (
  r: Pick<ExperimentResult, "verdict" | "splitPValue">
) =>
  r.verdict === "collecting" && r.splitPValue !== null && r.splitPValue < 0.001;

/** 0.0682114 as "6.82%". */
export const rateLabel = (rate: number) => `${(rate * 100).toFixed(2)}%`;

/** 0.0236917 as "+2.37". What rounds to 0 has no sign. */
export function pointsLabel(difference: number): string {
  const size = Math.abs(difference * 100).toFixed(2);
  if (size === "0.00") return size;
  return `${difference < 0 ? "−" : "+"}${size}`;
}

export const pValueLabel = (p: number) =>
  p < 0.0001 ? "under 0.0001" : p.toFixed(4);

/** "+2.37 points, 95% interval +1.16 to +3.58" */
export function differenceLabel(t: Test): string {
  const points = `${pointsLabel(t.difference)} points`;
  return t.low === null || t.high === null
    ? points
    : `${points}, 95% interval ${pointsLabel(t.low)} to ${pointsLabel(t.high)}`;
}

/** The stop dialog's action and what it says when it fails (R14). */
export type StopState = { n: number; error?: string };
export const INITIAL_STOP: StopState = { n: 0 };
export const STOP_FAILED = "We couldn't stop it. Please try again.";
