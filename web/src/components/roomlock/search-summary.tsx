"use client";
import { Search } from "lucide-react";
import { useState } from "react";

import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetTitle,
  SheetTrigger,
} from "@/components/ui/sheet";
import { fromISODate, plural } from "@/lib/dates";
import { cn } from "@/lib/utils";

import { SearchForm, type SearchFormValues } from "./search-form";

/** "15–17 Jan", "30 Jan – 2 Feb", or "Add dates". */
export function shortRange(checkIn?: string, checkOut?: string): string {
  const a = fromISODate(checkIn);
  const b = fromISODate(checkOut);
  if (!a || !b) return "Add dates";
  const month = (d: Date) => d.toLocaleDateString("en-GB", { month: "short" });
  if (a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth())
    return `${a.getDate()}–${b.getDate()} ${month(b)}`;
  return `${a.getDate()} ${month(a)} – ${b.getDate()} ${month(b)}`;
}

/** Below md the SearchForm is hidden; this pill opens it in a Sheet. */
export function SearchSummary({
  className,
  earliest,
  initial,
  onSearch,
}: {
  className?: string;
  earliest?: Date;
  initial: SearchFormValues;
  onSearch?: (v: Required<SearchFormValues>) => void;
}) {
  const [open, setOpen] = useState(false);
  return (
    <Sheet open={open} onOpenChange={setOpen}>
      <SheetTrigger
        className={cn(
          "border-input bg-card focus-visible:ring-ring flex min-h-12 w-full items-center gap-3 rounded-full border px-4 text-left text-sm outline-none focus-visible:ring-[3px] md:hidden",
          className
        )}
      >
        <Search className="size-4 shrink-0" aria-hidden />
        <span className="truncate">
          <strong className="font-semibold">
            {initial.city || "Where to?"}
          </strong>{" "}
          <span className="text-muted-foreground">
            · {shortRange(initial.checkIn, initial.checkOut)} ·{" "}
            {plural(initial.guests, "guest", "guests")}
          </span>
        </span>
        <span className="sr-only">Edit search</span>
      </SheetTrigger>
      <SheetContent>
        <SheetTitle className="font-display mb-1 text-xl font-bold">
          Edit search
        </SheetTitle>
        <SheetDescription className="text-muted-foreground mb-4 text-sm">
          Change where, when or who.
        </SheetDescription>
        <SearchForm
          earliest={earliest}
          initial={initial}
          onSearch={
            onSearch &&
            ((v) => {
              setOpen(false);
              onSearch(v);
            })
          }
        />
      </SheetContent>
    </Sheet>
  );
}
