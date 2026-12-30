import type { Experiment, ExperimentResult } from "./types";

// Experiments for the fake API and the tests (spec 016). A test checks them
// against api/openapi.yaml.

/** A running experiment with the form's first values and their plan. */
export const makeExperiment = (
  key: string,
  more: Partial<Experiment> = {}
): Experiment => ({
  key,
  description: "Average price per night under the total",
  treatmentPercent: 50,
  baselineBps: 1000,
  minimumEffectBps: 200,
  plannedVisitors: { control: 3841, treatment: 3841 },
  simulated: false,
  startedAt: "2026-12-29T23:30:00Z",
  stoppedAt: null,
  ...more,
});

export const planFixture = {
  data: { plannedVisitors: { control: 3841, treatment: 3841 } },
};

/** One running, one stopped and one simulated, in the API's order. */
export const experimentsMixed: Experiment[] = [
  makeExperiment("price-display-2", {
    description: "Average price per night, second try",
  }),
  makeExperiment("sim-aa-check", {
    description: "No difference, 20,000 invented visitors",
    simulated: true,
    plannedVisitors: { control: 1204, treatment: 10836 },
    treatmentPercent: 90,
    startedAt: "2026-12-20T00:00:00Z",
    stoppedAt: "2026-12-28T00:00:00Z",
  }),
  makeExperiment("price-display", {
    startedAt: "2026-12-01T12:00:00Z",
    stoppedAt: "2026-12-02T12:00:00Z",
  }),
];

/** Both first price keys are used, and what runs is another experiment. */
export const experimentsUsed: Experiment[] = [
  makeExperiment("hotel-photos"),
  makeExperiment("price-display-2", { stoppedAt: "2026-12-30T00:00:00Z" }),
  makeExperiment("price-display", { stoppedAt: "2026-12-30T00:00:00Z" }),
];

type Test = NonNullable<ExperimentResult["test"]>;
const WHEN = "2026-12-14T04:27:19Z";

/** A test whose variants have `visitors` each, or [control, treatment]. */
const makeTest = (
  [controlVisitors, treatmentVisitors]: [number, number],
  [control, treatment]: [number, number],
  low: number | null,
  high: number | null,
  pValue: number
): Test => ({
  control: {
    visitors: controlVisitors,
    booked: control,
    rate: control / controlVisitors,
  },
  treatment: {
    visitors: treatmentVisitors,
    booked: treatment,
    rate: treatment / treatmentVisitors,
  },
  difference: treatment / treatmentVisitors - control / controlVisitors,
  low,
  high,
  pValue,
});
const EQUAL: [number, number] = [3841, 3841];
const RARE: [number, number] = [18691, 2077];

type State = Omit<ExperimentResult, "experiment" | "visitors" | "booked"> & {
  visitors?: [number, number];
  /** Without a test. */
  booked?: number;
  plan?: [number, number];
  stopped?: true;
};
const undecided = { resultAt: null, splitPValue: 0.42, test: null };
const decided = { resultAt: WHEN, splitPValue: 0.9454435892 };

/** Each row of spec 016's table in 6.4, and what can come with it. */
const STATES: Record<string, State> = {
  "no-visitors": {
    ...undecided,
    verdict: "collecting",
    visitors: [0, 0],
    splitPValue: null,
  },
  collecting: {
    ...undecided,
    verdict: "collecting",
    visitors: [2459, 1],
    booked: 294,
  },
  "split-warning": {
    ...undecided,
    verdict: "collecting",
    visitors: [2459, 2101],
    booked: 280,
    splitPValue: 0.00099,
  },
  "split-unlucky": {
    ...undecided,
    verdict: "collecting",
    visitors: [2459, 2230],
    booked: 280,
    splitPValue: 0.001,
  },
  waiting: { ...decided, verdict: "collecting", test: null, booked: 511 },
  "stopped-early": {
    ...undecided,
    verdict: "stopped_early",
    visitors: [2459, 2431],
    booked: 294,
    // A warning is for a bug to fix now, and this one is over.
    splitPValue: 0.0001,
    stopped: true,
  },
  "split-broken": {
    ...decided,
    verdict: "invalid_split",
    splitPValue: 0.0000021,
    test: null,
    booked: 607,
  },
  better: {
    ...decided,
    verdict: "treatment_better",
    test: makeTest(EQUAL, [262, 353], 0.0115660251, 0.0358174688, 0.0001303426),
  },
  worse: {
    ...decided,
    verdict: "treatment_worse",
    test: makeTest(EQUAL, [384, 260], -0.0446, -0.02, 0.0000002),
  },
  "no-difference": {
    ...decided,
    verdict: "no_clear_difference",
    test: makeTest(EQUAL, [384, 400], -0.0094, 0.0177, 0.5464),
  },
  // Spec 015 section 6.4's own example.
  "borderline-better": {
    ...decided,
    verdict: "treatment_better",
    plan: RARE,
    visitors: [20000, 2222],
    test: makeTest(RARE, [1869, 237], -0.0002, 0.0284, 0.0433),
  },
  "borderline-none": {
    ...decided,
    verdict: "no_clear_difference",
    plan: RARE,
    visitors: [20000, 2222],
    test: makeTest(RARE, [1869, 182], -0.0247, -0.00001, 0.0512),
  },
  "nobody-booked": {
    ...decided,
    verdict: "no_clear_difference",
    test: makeTest(EQUAL, [0, 0], null, null, 1),
  },
};

const resultOf = (key: string, s: State): ExperimentResult => {
  const [control, treatment] = s.visitors ?? [4459, 4541];
  const [planned, plannedTreatment] = s.plan ?? EQUAL;
  return {
    experiment: makeExperiment(key, {
      description: `Average price, ${key}`,
      simulated: key.startsWith("sim-"),
      plannedVisitors: { control: planned, treatment: plannedTreatment },
      startedAt: "2026-12-01T12:00:00Z",
      stoppedAt: s.stopped ? "2026-12-20T00:00:00Z" : null,
    }),
    verdict: s.verdict,
    visitors: { control, treatment },
    booked: s.test
      ? s.test.control.booked + s.test.treatment.booked
      : (s.booked ?? 0),
    resultAt: s.resultAt,
    splitPValue: s.splitPValue,
    test: s.test,
  };
};

/** One result per state, and the same states for simulated experiments, by key. */
export const experimentResults: Record<string, ExperimentResult> =
  Object.fromEntries(
    Object.entries(STATES)
      .flatMap(([name, s]) => [
        [name, s] as const,
        [`sim-${name}`, { ...s, stopped: true as const }] as const,
      ])
      .map(([key, s]) => [key, resultOf(key, s)])
  );
