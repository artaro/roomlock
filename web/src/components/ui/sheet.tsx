"use client";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { X } from "lucide-react";

import { cn } from "@/lib/utils";
export const Sheet = DialogPrimitive.Root;
export const SheetTrigger = DialogPrimitive.Trigger;
export const SheetTitle = DialogPrimitive.Title;
export const SheetDescription = DialogPrimitive.Description;
export function SheetContent({
  className,
  children,
  onOpenAutoFocus,
  ...props
}: React.ComponentProps<typeof DialogPrimitive.Content>) {
  return (
    <DialogPrimitive.Portal>
      <DialogPrimitive.Overlay className="bg-overlay fixed inset-0 z-50" />
      <DialogPrimitive.Content
        data-slot="sheet-content"
        onOpenAutoFocus={(e) => {
          onOpenAutoFocus?.(e);
          if (!e.defaultPrevented) {
            e.preventDefault();
            (e.currentTarget as HTMLElement).focus();
          }
        }}
        tabIndex={-1}
        className={cn(
          "bg-popover text-popover-foreground shadow-overlay fixed inset-x-0 bottom-0 z-50 max-h-[85vh] overflow-y-auto rounded-t-2xl border-t p-5 outline-none",
          className
        )}
        {...props}
      >
        {children}
        <DialogPrimitive.Close
          className="hover:bg-accent focus-visible:ring-ring absolute top-3 right-3 inline-flex size-9 items-center justify-center rounded-md outline-none focus-visible:ring-[3px]"
          aria-label="Close"
        >
          <X className="size-4" />
        </DialogPrimitive.Close>
      </DialogPrimitive.Content>
    </DialogPrimitive.Portal>
  );
}
