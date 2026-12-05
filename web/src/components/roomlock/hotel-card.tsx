import { MapPin } from "lucide-react";
import { Card } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Price } from "./price";
import { Rating, Stars } from "./rating";
import type { HotelSummary } from "@/fixtures/types";

export function HotelCard({ hotel, nights }: { hotel: HotelSummary; nights: number }) {
  return (
    <Card className="flex flex-col gap-3 p-4 sm:flex-row sm:items-end sm:justify-between">
      <div className="min-w-0 space-y-1.5">
        <h3 className="line-clamp-2 text-lg font-semibold leading-snug" title={hotel.name}>
          <a href="/design/mockups/hotel" className="rounded-sm outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring">{hotel.name}</a>
        </h3>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-muted-foreground">
          <Stars n={hotel.stars} />
          <span className="inline-flex items-center gap-1"><MapPin className="size-3.5" aria-hidden />{hotel.city}</span>
        </div>
        <Rating value={hotel.rating} />
      </div>
      <div className="flex shrink-0 items-end justify-between gap-4 sm:flex-col sm:items-end sm:gap-2">
        <div className="sm:text-right">
          <div className="text-xs text-muted-foreground">from</div>
          <Price amount={hotel.fromPrice} className="text-xl font-semibold tabular-nums" />
          <div className="text-xs text-muted-foreground">for {nights} {nights === 1 ? "night" : "nights"}</div>
        </div>
        <Button asChild><a href="/design/mockups/hotel">See rooms</a></Button>
      </div>
    </Card>
  );
}
