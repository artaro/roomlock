import { Users } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import type { RoomType } from "@/fixtures/types";
import { plural } from "@/lib/dates";
import { cn } from "@/lib/utils";

import { HotelPhoto } from "./hotel-photo";
import { PerkBadges } from "./perk-badges";
import { Price } from "./price";
import { ReserveButton } from "./reserve-button";

/** One room type (005 R9): price, "Only N left", sold out, or no dates. */
export function RoomTypeRow({
  room,
  nights,
  reserveNote = false,
}: {
  room: RoomType;
  nights: number | null;
  reserveNote?: boolean;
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
      <div className="flex items-center justify-end gap-4 text-right">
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
              <div>
                <Price
                  amount={a.totalPrice}
                  className="font-display text-lg font-extrabold tabular-nums"
                />
                <div className="text-muted-foreground text-xs">
                  total, {plural(nights, "night", "nights")}
                </div>
              </div>
              {reserveNote ? (
                <ReserveButton roomName={room.name} />
              ) : (
                <Button aria-label={`Reserve ${room.name}`}>Reserve</Button>
              )}
            </>
          )}
      </div>
    </div>
  );
}
