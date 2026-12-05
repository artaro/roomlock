import { ImageIcon } from "lucide-react";

import { cn } from "@/lib/utils";

/** The photo slot: a placeholder until the API has an image field (005 section 4). */
export function HotelPhoto({ className }: { className?: string }) {
  return (
    <div
      data-slot="hotel-photo"
      className={cn(
        "bg-photo text-muted-foreground flex items-center justify-center",
        className
      )}
      aria-hidden
    >
      <ImageIcon className="size-7" />
    </div>
  );
}
