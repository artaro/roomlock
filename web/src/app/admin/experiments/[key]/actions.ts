"use server";
import { redirect } from "next/navigation";

import { stopExperiment } from "@/lib/api/experiments";
import { readSession } from "@/lib/api/session";
import { GENERIC_ERROR } from "@/lib/auth-state";
import { STOP_FAILED, type StopState } from "@/lib/experiment-result";
import { EXPERIMENT_KEY } from "@/lib/experiments";
import { one } from "@/lib/form-fields";
import { loginHref } from "@/lib/safe-next";

/**
 * Stop an experiment (spec 016 R14). A public POST endpoint, so the key is
 * checked first, and the API checks the role. The page shows it as stopped only
 * after the API's 200, by rendering it again from the server.
 */
export async function stopAction(
  prev: StopState,
  form: FormData
): Promise<StopState> {
  const n = (Number.isInteger(prev?.n) ? prev.n : 0) + 1;
  const key = one(form, "key", EXPERIMENT_KEY);
  if (!key) return { n, error: GENERIC_ERROR };
  const here = `/admin/experiments/${key}`;
  const session = await readSession();
  if (!session) redirect(loginHref(here));

  const out = await stopExperiment(key, session);
  if (out.kind === "unauthorized") redirect(loginHref(here));
  // Not an admin any more, or no such experiment: the page says which.
  if (["ok", "forbidden", "not_found"].includes(out.kind)) redirect(here);
  return { n, error: STOP_FAILED };
}
