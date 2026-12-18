import { Badge } from "@/components/ui/badge";
import type { Booking } from "@/fixtures/types";

const LABELS: Record<Booking["status"], string> = {
  confirmed: "Confirmed",
  pending: "Confirming payment",
  failed: "Payment failed",
  cancelled: "Cancelled",
};

const VARIANTS = {
  confirmed: "default",
  pending: "secondary",
  failed: "urgency",
  cancelled: "outline",
} as const;

/** A booking's status, shown next to its hotel name (spec 011 R14, R16). */
export function StatusBadge({ status }: { status: Booking["status"] }) {
  return <Badge variant={VARIANTS[status]}>{LABELS[status]}</Badge>;
}
