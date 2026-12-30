import { MapPin } from "lucide-react";

import { Card } from "@/components/ui/card";
import { Separator } from "@/components/ui/separator";
import type { HotelDetail, RoomType } from "@/fixtures/types";
import { plural } from "@/lib/dates";
import type { PriceVariant } from "@/lib/experiments";

import { Rating, Stars } from "./rating";
import type { ReserveStay } from "./reserve-button";
import { RoomTypeRow } from "./room-type-row";

/** The hotel page's heading block (005 R9): map link and description only when present. */
/** On the real page the map link opens OpenStreetMap in a new tab (006 R20); the mockups keep "#map". */
export function HotelOverview({
  hotel,
  mapHref,
}: {
  hotel: HotelDetail;
  mapHref?: (lat: number, lng: number) => string;
}) {
  const hasMap = hotel.lat !== null && hotel.lng !== null; // 0 is a real coordinate
  return (
    <div className="space-y-3">
      <h1 className="font-display text-2xl font-extrabold tracking-tight sm:text-3xl">
        {hotel.name}
      </h1>
      <div className="text-muted-foreground flex flex-wrap items-center gap-x-4 gap-y-2 text-sm">
        <Stars n={hotel.stars} />
        <span className="inline-flex items-center gap-1">
          <MapPin className="size-3.5" aria-hidden />
          {hotel.city}
        </span>
        {hasMap && (
          <a
            href={mapHref ? mapHref(hotel.lat!, hotel.lng!) : "#map"}
            {...(mapHref
              ? { target: "_blank", rel: "noopener noreferrer" }
              : {})}
            className="text-primary focus-visible:ring-ring inline-flex min-h-6 items-center rounded-sm underline-offset-4 outline-none hover:underline focus-visible:ring-[3px]"
          >
            View on map
            {mapHref && <span className="sr-only"> (opens in a new tab)</span>}
          </a>
        )}
      </div>
      <Rating value={hotel.rating} />
      {hotel.description !== "" && (
        <p className="max-w-prose leading-relaxed">{hotel.description}</p>
      )}
    </div>
  );
}

/** Room types in the API's order, or the no-fit message (005 R9). */
/** `reserveNote`: Reserve opens the "Booking opens in a later release" note (006 R21). */
export function RoomList({
  rooms,
  nights,
  guests,
  reserve,
  experiment,
}: {
  rooms: RoomType[];
  nights: number | null;
  guests: number;
  reserve?: ReserveStay;
  /** The visitor's variant, when the price experiment runs for this stay (016 R2). */
  experiment?: PriceVariant;
}) {
  const firstPriced = rooms.find((r) => r.availability?.totalPrice);
  if (rooms.length === 0) {
    return (
      <p className="text-muted-foreground rounded-xl border border-dashed px-6 py-10 text-center text-sm">
        No rooms fit {plural(guests, "guest", "guests")}. Try fewer guests.
      </p>
    );
  }
  return (
    <Card className="px-4">
      {rooms.map((r, i) => (
        <div key={r.id}>
          {i > 0 && <Separator />}
          <RoomTypeRow
            room={r}
            nights={nights}
            reserve={reserve}
            experiment={experiment}
            reportSeen={r === firstPriced}
          />
        </div>
      ))}
    </Card>
  );
}
