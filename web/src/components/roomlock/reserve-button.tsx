"use client";
import { Button } from "@/components/ui/button";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";

/** Reserve, until booking exists: an honest note, no request (006 R21). Checkout replaces it in 011. */
export function ReserveButton({ roomName }: { roomName: string }) {
  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button aria-label={`Reserve ${roomName}`}>Reserve</Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-56 text-sm">
        Booking opens in a later release.
      </PopoverContent>
    </Popover>
  );
}
