import Link from "next/link";
import type { ReactNode } from "react";

import { Card } from "@/components/ui/card";
import { plural, stayLabel } from "@/lib/dates";

import { PerkBadges } from "./perk-badges";
import { Price } from "./price";

/**
 * The stay on the checkout and trip pages (spec 011 R9, R14): hotel (with an
 * optional status badge beside it), room, dates, nights, guests, and the
 * total right-aligned. Only strings and numbers come in (P8).
 */
export function StaySummary({
  hotelName,
  hotelHref,
  badge,
  roomName,
  freeCancellation,
  breakfastIncluded,
  checkIn,
  checkOut,
  nights,
  guests,
  totalPrice,
}: {
  hotelName: string;
  hotelHref: string;
  badge?: ReactNode;
  roomName: string;
  freeCancellation?: boolean;
  breakfastIncluded?: boolean;
  checkIn: string;
  checkOut: string;
  nights: number;
  guests: number;
  totalPrice: string;
}) {
  return (
    <Card className="gap-3 p-4">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <Link
          href={hotelHref}
          className="font-display text-primary focus-visible:ring-ring inline-flex min-h-6 items-center rounded-sm text-lg font-extrabold outline-none hover:underline focus-visible:ring-[3px]"
        >
          {hotelName}
        </Link>
        {badge}
      </div>
      <div className="space-y-1">
        <p className="font-semibold">{roomName}</p>
        <PerkBadges
          freeCancellation={freeCancellation ?? false}
          breakfastIncluded={breakfastIncluded ?? false}
        />
      </div>
      <div className="flex items-end justify-between gap-4">
        <p className="text-muted-foreground text-sm">
          {stayLabel(checkIn, checkOut)} · {plural(nights, "night", "nights")} ·{" "}
          {plural(guests, "guest", "guests")}
        </p>
        <div className="text-right">
          <Price
            amount={totalPrice}
            className="font-display text-lg font-extrabold tabular-nums"
          />
          <div className="text-muted-foreground text-xs">total</div>
        </div>
      </div>
    </Card>
  );
}
