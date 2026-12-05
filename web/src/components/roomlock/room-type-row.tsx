import { Users } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Price } from "./price";
import { cn } from "@/lib/utils";
import type { RoomType } from "@/fixtures/types";

export function RoomTypeRow({ room, nights }: { room: RoomType; nights: number | null }) {
  const a = room.availability;
  const soldOut = a !== null && !a.available;
  return (
    <div className={cn("flex flex-col gap-3 py-4 sm:flex-row sm:items-center sm:justify-between", soldOut && "text-muted-foreground")}>
      <div className="space-y-1">
        <div className="font-display font-bold">{room.name}</div>
        <div className="inline-flex items-center gap-1 text-sm text-muted-foreground"><Users className="size-3.5" aria-hidden />Sleeps {room.capacity}</div>
      </div>
      <div className="flex items-center justify-between gap-4 sm:justify-end">
        {a === null && <span className="text-sm text-muted-foreground">Add dates to see prices</span>}
        {soldOut && <span className="text-sm">Sold out for these dates</span>}
        {a !== null && a.available && a.totalPrice !== null && (
          <>
            <div className="sm:text-right">
              <div className="flex flex-wrap items-center gap-2 sm:justify-end">
                {a.roomsLeft <= 3 && <Badge variant="urgency">Only {a.roomsLeft} left</Badge>}
                <Price amount={a.totalPrice} className="font-display text-lg font-extrabold tabular-nums" />
              </div>
              <div className="text-xs text-muted-foreground">total, {nights} {nights === 1 ? "night" : "nights"}</div>
            </div>
            <Button>Reserve</Button>
          </>
        )}
      </div>
    </div>
  );
}
