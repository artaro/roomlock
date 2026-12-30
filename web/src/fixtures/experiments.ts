import type { Experiment } from "./types";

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
