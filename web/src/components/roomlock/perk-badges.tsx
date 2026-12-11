import { CircleCheck, Coffee } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { cn } from "@/lib/utils";

/**
 * "Free cancellation" and "Breakfast included" (020 R14 to R16). The icons are
 * decoration: the text carries the meaning. `muted` greys them on a sold-out
 * row with text colour, not opacity, so contrast still meets 005 R2.
 */
export function PerkBadges({
  freeCancellation,
  breakfastIncluded,
  align = "start",
  muted = false,
  className,
}: {
  freeCancellation: boolean;
  breakfastIncluded: boolean;
  align?: "start" | "end";
  muted?: boolean;
  className?: string;
}) {
  if (!freeCancellation && !breakfastIncluded) return null;
  const badge = cn(muted && "text-muted-foreground");
  return (
    <div
      data-slot="perk-badges"
      className={cn(
        "flex flex-wrap gap-1.5",
        align === "end" && "justify-end",
        className
      )}
    >
      {freeCancellation && (
        <Badge variant="secondary" className={badge}>
          <CircleCheck className="size-3.5" aria-hidden />
          Free cancellation
        </Badge>
      )}
      {breakfastIncluded && (
        <Badge variant="secondary" className={badge}>
          <Coffee className="size-3.5" aria-hidden />
          Breakfast included
        </Badge>
      )}
    </div>
  );
}
