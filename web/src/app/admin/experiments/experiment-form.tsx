"use client";
import { useActionState, useEffect, useRef } from "react";

import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  type ExperimentFormState,
  type Field,
  FIELDS,
  INITIAL_EXPERIMENT,
  type Plan,
} from "@/lib/experiment-form";

import { experimentAction } from "./actions";

const LABELS: Record<Field, string> = {
  description: "Description",
  treatmentPercent: "Visitors who see the treatment (%)",
  baselineBps: "Usual booking rate (%)",
  minimumEffectBps: "Smallest rise worth finding (points)",
};
const UNITS: Record<Field, string> = {
  description: "",
  treatmentPercent: "%",
  baselineBps: "%",
  minimumEffectBps: " points",
};

/**
 * Plans, then starts, the price experiment (spec 016 R12, R13). Two steps in
 * one form, so it works without JavaScript too: the plan's step sends exactly
 * the values that were checked, as hidden fields.
 */
export function ExperimentForm() {
  const [state, action, pending] = useActionState(
    experimentAction,
    INITIAL_EXPERIMENT
  );
  const { plan } = state;
  // Each answer re-mounts the fields, and a new step has other buttons, so the
  // focus moves: to the first wrong field, or to the new step's heading.
  const heading = useRef<HTMLHeadingElement>(null);
  const planned = plan !== undefined;
  const shown = useRef(planned);
  useEffect(() => {
    if (state.n === 0) return; // nothing was pressed yet
    const wrong = FIELDS.find((f) => state.fieldErrors[f]);
    if (wrong) document.getElementById(wrong)?.focus();
    else if (
      shown.current !== planned ||
      document.activeElement === document.body
    )
      heading.current?.focus();
    shown.current = planned;
  }, [state, planned]);

  return (
    <Card className="p-4 sm:p-6">
      <form action={action} noValidate className="space-y-4">
        <h2
          ref={heading}
          tabIndex={-1}
          className="font-display text-lg font-bold outline-none"
        >
          {planned ? "The plan" : "Start a price experiment"}
        </h2>
        {state.formError && (
          <Alert variant="destructive">{state.formError}</Alert>
        )}
        {plan ? (
          <PlanStep state={state} plan={plan} pending={pending} />
        ) : (
          <FieldsStep state={state} pending={pending} />
        )}
      </form>
    </Card>
  );
}

function FieldsStep({
  state,
  pending,
}: {
  state: ExperimentFormState;
  pending: boolean;
}) {
  return (
    <>
      <p className="text-muted-foreground text-sm">
        The control shows today&apos;s price. The treatment adds the average
        price per night under it.
      </p>
      {FIELDS.map((f) => {
        const error = state.fieldErrors[f];
        return (
          <div key={f} className="space-y-2">
            <Label htmlFor={f}>{LABELS[f]}</Label>
            <Input
              key={state.n}
              id={f}
              name={f}
              autoComplete="off"
              inputMode={f === "description" ? undefined : "decimal"}
              // Far over every limit, and far under the size an action accepts.
              maxLength={1000}
              defaultValue={state.values[f]}
              aria-invalid={error ? true : undefined}
              aria-describedby={error ? `${f}-error` : undefined}
            />
            {error && (
              <p id={`${f}-error`} className="text-destructive text-sm">
                {error}
              </p>
            )}
          </div>
        );
      })}
      <Button type="submit" name="step" value="check" disabled={pending}>
        {pending ? "Checking…" : "Check the plan"}
      </Button>
    </>
  );
}

function PlanStep({
  state,
  plan,
  pending,
}: {
  state: ExperimentFormState;
  plan: Plan;
  pending: boolean;
}) {
  return (
    <>
      <p>
        This needs {plan.control.toLocaleString("en-US")} visitors in the
        control and {plan.treatment.toLocaleString("en-US")} in the treatment.
      </p>
      <dl className="space-y-3 text-sm">
        {FIELDS.map((f) => (
          <div key={f}>
            <dt className="text-muted-foreground">
              {LABELS[f].replace(/ \(.*\)$/, "")}
            </dt>
            <dd className="font-medium break-words">
              {state.values[f].trim()}
              {UNITS[f]}
            </dd>
          </div>
        ))}
      </dl>
      {FIELDS.map((f) => (
        <input key={f} type="hidden" name={f} value={state.values[f]} />
      ))}
      <p className="text-sm">
        It can&apos;t be changed after it starts, only stopped.
      </p>
      <div className="flex flex-wrap gap-3">
        <Button type="submit" name="step" value="start" disabled={pending}>
          {pending ? "Working…" : "Start experiment"}
        </Button>
        <Button
          type="submit"
          name="step"
          value="change"
          variant="outline"
          disabled={pending}
        >
          Change
        </Button>
      </div>
    </>
  );
}
