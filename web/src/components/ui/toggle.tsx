"use client";
import * as TogglePrimitive from "@radix-ui/react-toggle";

import { cn } from "@/lib/utils";
export function ToggleChip({
  className,
  ...props
}: React.ComponentProps<typeof TogglePrimitive.Root>) {
  return (
    <TogglePrimitive.Root
      data-slot="toggle-chip"
      className={cn(
        "border-input bg-card hover:bg-accent focus-visible:ring-ring focus-visible:ring-offset-background data-[state=on]:border-primary data-[state=on]:bg-primary-subtle data-[state=on]:text-primary inline-flex h-9 items-center gap-1.5 rounded-full border px-3.5 text-sm font-medium outline-none focus-visible:ring-[3px] focus-visible:ring-offset-2 data-[state=on]:font-semibold [&_svg]:size-3.5",
        className
      )}
      {...props}
    />
  );
}
