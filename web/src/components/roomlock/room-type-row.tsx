import { Users } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import type { RoomType } from "@/fixtures/types";
import { plural } from "@/lib/dates";
import type { PriceVariant } from "@/lib/experiments";
import { averageTHB } from "@/lib/money";
import { cn } from "@/lib/utils";

import { HotelPhoto } from "./hotel-photo";
import { PerkBadges } from "./perk-badges";
import { Price } from "./price";
import { ReserveButton, type ReserveStay } from "./reserve-button";
import { SeenPrice } from "./seen-price";

/** One room type (005 R9): price, "Only N left", sold out, or no dates. */
// A server component: it makes the Reserve key, so the browser never does.
export function RoomTypeRow({
  room,
  nights,
  reserve,
  experiment,
  reportSeen,
}: {
  room: RoomType;
  nights: number | null;
  /** The stay to reserve, on the real hotel page only (011 R8); mockups get a plain button. */
  reserve?: ReserveStay;
  /** The visitor's variant in the price experiment (016 R3). */
  experiment?: PriceVariant;
  /** This row's price is the one that counts the visitor (016 R4). */
  reportSeen?: boolean;
}) {
  const a = room.availability;
  const soldOut = a !== null && !a.available;
  const fewLeft =
    a !== null && a.available && a.roomsLeft >= 1 && a.roomsLeft <= 3;
  return (
    <div
      data-slot="room-type-row"
      className={cn(
        "flex flex-col gap-3 py-4 sm:flex-row sm:items-center sm:justify-between",
        soldOut && "text-muted-foreground"
      )}
    >
      <div className="flex min-w-0 flex-col gap-3 sm:flex-row sm:items-center">
        {/* Photo slot: full width on phones, a thumbnail from sm up (020 R10). */}
        <HotelPhoto
          photo={room.photo}
          sizes="(min-width: 640px) 96px, calc(100vw - 64px)"
          className="aspect-[16/9] w-full shrink-0 rounded-lg sm:aspect-[4/3] sm:w-24 sm:[&_svg]:size-5"
        />
        <div className="min-w-0 space-y-1">
          {/* "Only N left" sits by the name: it is this room type that is running out. */}
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <h3 className="font-display font-bold">{room.name}</h3>
            {fewLeft && (
              <Badge variant="urgency">Only {a.roomsLeft} left</Badge>
            )}
          </div>
          {/* The room's perks sit on its guests line (020 R14), away from the price. */}
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
            <div className="text-muted-foreground inline-flex items-center gap-1 text-sm">
              <Users className="size-3.5" aria-hidden />
              Up to {plural(room.capacity, "guest", "guests")}
            </div>
            <PerkBadges
              freeCancellation={room.freeCancellation}
              breakfastIncluded={room.breakfastIncluded}
              muted={soldOut}
            />
          </div>
        </div>
      </div>
      {/* Price is always right-aligned next to Reserve, so nothing beside it moves it. */}
      <div className="flex flex-wrap items-center justify-end gap-x-4 gap-y-1 text-right">
        {a === null && (
          <span className="text-muted-foreground text-sm">
            Add dates to see prices
          </span>
        )}
        {soldOut && <span className="text-sm">Sold out for these dates</span>}
        {a !== null &&
          a.available &&
          a.totalPrice !== null &&
          nights !== null && (
            <>
              <StayPrice
                total={a.totalPrice}
                nights={nights}
                experiment={experiment}
                reportSeen={reportSeen}
              />
              {reserve ? (
                <ReserveButton
                  roomTypeId={room.id}
                  roomName={room.name}
                  stay={reserve}
                  // One fresh key per row per server render (R8).
                  idempotencyKey={crypto.randomUUID()}
                />
              ) : (
                <Button aria-label={`Reserve ${room.name}`}>Reserve</Button>
              )}
            </>
          )}
      </div>
    </div>
  );
}

/**
 * The total, the biggest price in both variants of the price experiment. The
 * treatment adds the average per night. The control keeps that line's space,
 * unseen, so that both variants put every price in the same place (016 R3).
 */
function StayPrice({
  total,
  nights,
  experiment,
  reportSeen,
}: {
  total: string;
  nights: number;
  experiment?: PriceVariant;
  reportSeen?: boolean;
}) {
  const lines = (
    <>
      <Price
        amount={total}
        className="font-display text-lg font-extrabold tabular-nums"
      />
      <div className="text-muted-foreground text-xs">
        total, {plural(nights, "night", "nights")}
      </div>
      {experiment && (
        <div
          className={cn(
            "text-muted-foreground text-xs",
            experiment.variant === "control" && "invisible"
          )}
        >
          avg {averageTHB(total, nights)} a night
        </div>
      )}
    </>
  );
  return experiment && reportSeen ? (
    <SeenPrice {...experiment}>{lines}</SeenPrice>
  ) : (
    <div>{lines}</div>
  );
}
