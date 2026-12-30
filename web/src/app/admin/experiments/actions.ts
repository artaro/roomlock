"use server";
import { redirect } from "next/navigation";

import type { Outcome } from "@/lib/api/client";
import { experimentsApi } from "@/lib/api/experiments";
import { readSession } from "@/lib/api/session";
import { GENERIC_ERROR } from "@/lib/auth-state";
import {
  checkExperiment,
  type ExperimentFormState,
  type ExperimentInput,
  type Field,
  FIELD_ERRORS,
  FIELDS,
  INITIAL_EXPERIMENT,
  type Plan,
  START_ERRORS,
  type Values,
} from "@/lib/experiment-form";
import { nextPriceKey, PRICE_KEY } from "@/lib/experiments";
import { one } from "@/lib/form-fields";
import { loginHref } from "@/lib/safe-next";

const HERE = "/admin/experiments";
const STEPS = /^(check|change|start)$/;

/** The plan of the last answer. It comes back from the browser, so its form is checked. */
function lastPlan(prev: ExperimentFormState): Plan | undefined {
  const p = prev?.plan;
  return Number.isInteger(p?.control) && Number.isInteger(p?.treatment)
    ? { control: p!.control, treatment: p!.treatment }
    : undefined;
}

/**
 * The buttons of the experiment form (spec 016 R12, R13): "Check the plan",
 * "Change" and "Start experiment". A public POST endpoint, so every step checks
 * every field again, and the API checks the role.
 */
export async function experimentAction(
  prev: ExperimentFormState,
  form: FormData
): Promise<ExperimentFormState> {
  const n = (Number.isInteger(prev?.n) ? prev.n : 0) + 1;
  const step = one(form, "step", STEPS);
  // Any length: a long description gets its own text, not the generic one.
  const got = FIELDS.map((f) => [f, one(form, f, () => true)] as const);
  const values = Object.fromEntries(
    got.map(([f, v]) => [f, v ?? INITIAL_EXPERIMENT.values[f]])
  ) as Values;
  if (!step || got.some(([, v]) => v === undefined))
    return { n, values, fieldErrors: {}, formError: GENERIC_ERROR };
  if (step === "change") return { n, values, fieldErrors: {} };

  const { input, errors } = checkExperiment(values);
  if (errors) return { n, values, fieldErrors: errors };
  const session = await readSession();
  if (!session) redirect(loginHref(HERE));
  return step === "check"
    ? check(n, values, input, session)
    : start(n, values, input, session, lastPlan(prev));
}

/** Signed out, or no longer an admin: the page says which (R10). */
function leaveUnlessAdmin(out: Outcome<unknown>) {
  if (out.kind === "unauthorized") redirect(loginHref(HERE));
  if (out.kind === "forbidden") redirect(HERE);
}

/** The API refused a value that the form allows: the field it names shows its text. */
function refused(
  n: number,
  values: Values,
  field: string
): ExperimentFormState {
  return FIELDS.includes(field as Field)
    ? {
        n,
        values,
        fieldErrors: { [field]: FIELD_ERRORS[field as Field] },
      }
    : { n, values, fieldErrors: {}, formError: GENERIC_ERROR };
}

async function check(
  n: number,
  values: Values,
  input: ExperimentInput,
  session: string
): Promise<ExperimentFormState> {
  const out = await experimentsApi.planExperiment(
    { key: nextPriceKey([]), ...input },
    { session }
  );
  leaveUnlessAdmin(out);
  if (out.kind === "invalid") return refused(n, values, out.field);
  if (out.kind !== "ok")
    return { n, values, fieldErrors: {}, formError: GENERIC_ERROR };
  return { n, values, fieldErrors: {}, plan: out.data.data.plannedVisitors };
}

async function start(
  n: number,
  values: Values,
  input: ExperimentInput,
  session: string,
  plan: Plan | undefined
): Promise<ExperimentFormState> {
  const failed = (formError: string): ExperimentFormState => ({
    n,
    values,
    fieldErrors: {},
    formError,
    plan,
  });
  const list = await experimentsApi.listExperiments({ session });
  leaveUnlessAdmin(list);
  if (list.kind !== "ok") return failed(GENERIC_ERROR);
  const experiments = list.data.data;
  if (experiments.some((e) => PRICE_KEY.test(e.key) && e.stoppedAt === null))
    return failed(START_ERRORS.running);

  const key = nextPriceKey(experiments.map((e) => e.key));
  const out = await experimentsApi.createExperiment(
    { key, ...input },
    { session }
  );
  leaveUnlessAdmin(out);
  if (out.kind === "ok") redirect(`${HERE}/${key}`);
  if (out.kind === "conflict") return failed(START_ERRORS.taken);
  if (out.kind === "invalid") return refused(n, values, out.field);
  // A 500, or no answer: it may have started. Not retried (R13).
  return failed(START_ERRORS.unknown);
}
