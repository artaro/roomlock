import { Badge } from "@/components/ui/badge";
import type { Experiment } from "@/fixtures/types";

/**
 * What an experiment is, shown next to its name (spec 016 R11, R17). Without
 * "Simulated", a screenshot could pass for a real test.
 */
export function ExperimentBadges({
  experiment: e,
}: {
  experiment: Pick<Experiment, "simulated" | "stoppedAt">;
}) {
  return (
    <>
      {e.simulated && <Badge variant="urgency">Simulated</Badge>}
      <Badge variant={e.stoppedAt === null ? "default" : "outline"}>
        {e.stoppedAt === null ? "Running" : "Stopped"}
      </Badge>
    </>
  );
}
