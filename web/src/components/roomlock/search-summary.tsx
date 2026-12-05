"use client";
import { Search } from "lucide-react";
import { Sheet, SheetContent, SheetDescription, SheetTitle, SheetTrigger } from "@/components/ui/sheet";
import { cn } from "@/lib/utils";
import { SearchForm } from "./search-form";

/** Below md the SearchForm is hidden; this pill opens it in a Sheet. */
export function SearchSummary({ className, earliest }: { className?: string; earliest?: Date }) {
  return (
    <Sheet>
      <SheetTrigger
        className={cn(
          "flex min-h-12 w-full items-center gap-3 rounded-full border border-input bg-card px-4 text-left text-sm outline-none focus-visible:ring-[3px] focus-visible:ring-ring md:hidden",
          className,
        )}
      >
        <Search className="size-4 shrink-0" aria-hidden />
        <span className="truncate">
          <strong className="font-semibold">Bangkok</strong> <span className="text-muted-foreground">· 15–17 Jan · 2 guests</span>
        </span>
        <span className="sr-only">Edit search</span>
      </SheetTrigger>
      <SheetContent>
        <SheetTitle className="mb-1 font-display text-xl font-bold">Edit search</SheetTitle>
        <SheetDescription className="mb-4 text-sm text-muted-foreground">Change where, when or who.</SheetDescription>
        <SearchForm earliest={earliest} />
      </SheetContent>
    </Sheet>
  );
}
