// The form that plans and starts an experiment (spec 016 R12, R13). The rates
// are percentages in the form and whole basis points in the API: 2.5 is 250.

/** 015's limits. A test compares them with api/openapi.yaml. */
export const LIMITS = {
  description: { min: 1, max: 200 },
  treatmentPercent: { min: 10, max: 90 },
  baselineBps: { min: 10, max: 9000 },
  minimumEffectBps: { min: 10, max: 5000 },
  /** baselineBps and minimumEffectBps together. */
  sumBps: 9900,
} as const;

/** The fields' names, in the form's order. They are the API's names. */
export const FIELDS = [
  "description",
  "treatmentPercent",
  "baselineBps",
  "minimumEffectBps",
] as const;
export type Field = (typeof FIELDS)[number];
export type Values = Record<Field, string>;
export type Errors = Partial<Record<Field, string>>;

export const FIELD_ERRORS: Record<Field, string> = {
  description: "Write 1 to 200 characters, without line breaks.",
  treatmentPercent: "Enter a whole number from 10 to 90.",
  baselineBps: "Enter a rate from 0.1 to 90, with at most two decimals.",
  minimumEffectBps: "Enter 0.1 to 50 points, with at most two decimals.",
};
export const SUM_ERROR =
  "The usual rate and the rise can't add up to more than 99%.";

export const START_ERRORS = {
  running:
    "The price experiment is already running. Stop it before you start another.",
  taken: "Someone just started this experiment. Reload the page.",
  unknown: "We don't know if it started. Reload the page before you try again.",
} as const;

export type Plan = { control: number; treatment: number };

/** What the form's action hands back. `n` counts submits, so the fields re-mount. */
export type ExperimentFormState = {
  n: number;
  values: Values;
  fieldErrors: Errors;
  formError?: string;
  /** Set once the API has answered with the plan for exactly `values`. */
  plan?: Plan;
};

export const INITIAL_EXPERIMENT: ExperimentFormState = {
  n: 0,
  values: {
    description: "",
    treatmentPercent: "50",
    baselineBps: "10",
    minimumEffectBps: "2",
  },
  fieldErrors: {},
};

/** The body of a plan or a create, without its key. */
export type ExperimentInput = {
  description: string;
  treatmentPercent: number;
  baselineBps: number;
  minimumEffectBps: number;
};

const PERCENT = /^(\d{1,2})(?:\.(\d{1,2}))?$/;

/** "2.5" as 250, read from its digits: 0.29 * 100 isn't 29 in floating point. */
function toBps(raw: string): number | undefined {
  const m = PERCENT.exec(raw);
  return m
    ? Number(m[1]) * 100 + Number((m[2] ?? "").padEnd(2, "0"))
    : undefined;
}

const within = (
  n: number | undefined,
  { min, max }: { min: number; max: number }
): n is number => n !== undefined && n >= min && n <= max;

/** Checks every field, so that each wrong one shows its text at once (R12). */
export function checkExperiment(
  values: Values
):
  | { input: ExperimentInput; errors?: undefined }
  | { input?: undefined; errors: Errors } {
  const errors: Errors = {};
  const description = values.description.trim();
  if (
    !within([...description].length, LIMITS.description) ||
    /\p{Cc}/u.test(description)
  )
    errors.description = FIELD_ERRORS.description;

  const share = values.treatmentPercent.trim();
  const treatmentPercent = /^\d{1,2}$/.test(share) ? Number(share) : undefined;
  const baselineBps = toBps(values.baselineBps.trim());
  const minimumEffectBps = toBps(values.minimumEffectBps.trim());
  const shareOk = within(treatmentPercent, LIMITS.treatmentPercent);
  const baselineOk = within(baselineBps, LIMITS.baselineBps);
  const effectOk = within(minimumEffectBps, LIMITS.minimumEffectBps);
  if (!shareOk) errors.treatmentPercent = FIELD_ERRORS.treatmentPercent;
  if (!baselineOk) errors.baselineBps = FIELD_ERRORS.baselineBps;
  if (!effectOk) errors.minimumEffectBps = FIELD_ERRORS.minimumEffectBps;
  if (baselineOk && effectOk && baselineBps + minimumEffectBps > LIMITS.sumBps)
    errors.minimumEffectBps = SUM_ERROR;

  if (Object.keys(errors).length > 0 || !shareOk || !baselineOk || !effectOk)
    return { errors };
  return {
    input: { description, treatmentPercent, baselineBps, minimumEffectBps },
  };
}
