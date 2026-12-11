import type { Ref } from "react";

import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import type { HotelSummary } from "@/fixtures/types";
import { plural } from "@/lib/dates";

import { HotelPhoto } from "./hotel-photo";
import { PerkBadges } from "./perk-badges";
import { Price } from "./price";
import { Rating, Stars } from "./rating";

const HOTEL_HREF = "/design/mockups/hotel";

/** `href` is the hotel page for this search (006 R8); the mockups use the hotel mockup. */
export function HotelCard({
  hotel,
  nights,
  href = HOTEL_HREF,
  linkRef,
}: {
  hotel: HotelSummary;
  nights: number;
  href?: string;
  linkRef?: Ref<HTMLAnchorElement>;
}) {
  return (
    <Card className="flex flex-col overflow-hidden sm:flex-row">
      <HotelPhoto
        photo={hotel.photo}
        sizes="(min-width: 640px) 224px, calc(100vw - 32px)"
        className="aspect-[16/9] sm:aspect-auto sm:w-56 sm:shrink-0"
      />
      <div className="flex min-w-0 flex-1 flex-col gap-2 p-4 sm:p-5">
        <div className="flex items-start justify-between gap-3">
          {/* Long names wrap to two lines, then end with an ellipsis; the full name is in title. */}
          <h3
            className="line-clamp-2 min-w-0 text-lg leading-snug font-bold"
            title={hotel.name}
          >
            <a
              ref={linkRef}
              href={href}
              className="focus-visible:ring-ring rounded-sm outline-none hover:underline focus-visible:ring-[3px]"
            >
              {hotel.name}
            </a>
          </h3>
          <Stars n={hotel.stars} />
        </div>
        <div className="text-muted-foreground text-sm">{hotel.city}</div>
        <Rating value={hotel.rating} />
        <div className="mt-auto flex items-end justify-end gap-4 pt-2">
          <div className="text-right">
            {/* The perks of the room behind "from", so they sit right above it (020 R15). */}
            <PerkBadges
              freeCancellation={hotel.freeCancellation}
              breakfastIncluded={hotel.breakfastIncluded}
              align="end"
              className="mb-1.5"
            />
            <div className="text-muted-foreground text-xs">from</div>
            <Price
              amount={hotel.fromPrice}
              className="font-display text-[22px] font-extrabold tabular-nums"
            />
            <div className="text-muted-foreground text-xs">
              total, {plural(nights, "night", "nights")}
            </div>
          </div>
          <Button variant="outline" asChild>
            <a href={href} aria-label={`See rooms at ${hotel.name}`}>
              See rooms
            </a>
          </Button>
        </div>
      </div>
    </Card>
  );
}
