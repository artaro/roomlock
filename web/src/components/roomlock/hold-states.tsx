import { CalendarX, SearchX } from "lucide-react";
import Link from "next/link";

import { Button } from "@/components/ui/button";
import { EXPIRED } from "@/lib/booking-messages";

import { EmptyState } from "./states";

/** A hold that ended or was let go (spec 011 R9, R10): no charge, pick again. */
export function HoldEnded({
  hotelHref,
  released = false,
}: {
  hotelHref: string;
  released?: boolean;
}) {
  return (
    <EmptyState
      icon={CalendarX}
      title={released ? "You let this room go." : EXPIRED.title}
      help={EXPIRED.help}
      action={
        <Button variant="outline" asChild>
          <Link href={hotelHref}>Choose dates again</Link>
        </Button>
      }
    />
  );
}

/** A hold this guest can't see: unknown, or someone else's (R9). */
export function HoldNotFound() {
  return (
    <EmptyState
      icon={SearchX}
      title="We couldn't find this hold"
      help="It may belong to another account, or the link may be wrong."
      action={
        <Button variant="outline" asChild>
          <Link href="/">Back to search</Link>
        </Button>
      }
    />
  );
}
