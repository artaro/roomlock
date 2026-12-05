import { Card } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { plural } from "@/lib/dates";
import type { HotelSummary } from "@/fixtures/types";
import { HotelPhoto } from "./hotel-photo";
import { Price } from "./price";
import { Rating, Stars } from "./rating";

const HOTEL_HREF = "/design/mockups/hotel";

export function HotelCard({ hotel, nights }: { hotel: HotelSummary; nights: number }) {
  return (
    <Card className="flex flex-col overflow-hidden sm:flex-row">
      <HotelPhoto className="aspect-[16/9] sm:aspect-auto sm:w-56 sm:shrink-0" />
      <div className="flex min-w-0 flex-1 flex-col gap-2 p-4 sm:p-5">
        <div className="flex items-start justify-between gap-3">
          {/* Long names wrap to two lines, then end with an ellipsis; the full name is in title. */}
          <h3 className="line-clamp-2 min-w-0 text-lg font-bold leading-snug" title={hotel.name}>
            <a href={HOTEL_HREF} className="rounded-sm outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring">
              {hotel.name}
            </a>
          </h3>
          <Stars n={hotel.stars} />
        </div>
        <div className="text-sm text-muted-foreground">{hotel.city}</div>
        <Rating value={hotel.rating} />
        <div className="mt-auto flex items-end justify-end gap-4 pt-2">
          <div className="text-right">
            <div className="text-xs text-muted-foreground">from</div>
            <Price amount={hotel.fromPrice} className="font-display text-[22px] font-extrabold tabular-nums" />
            <div className="text-xs text-muted-foreground">total, {plural(nights, "night", "nights")}</div>
          </div>
          <Button variant="outline" asChild>
            <a href={HOTEL_HREF} aria-label={`See rooms at ${hotel.name}`}>See rooms</a>
          </Button>
        </div>
      </div>
    </Card>
  );
}
