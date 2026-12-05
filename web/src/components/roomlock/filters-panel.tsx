"use client";
import { SlidersHorizontal, Star } from "lucide-react";
import { ToggleChip } from "@/components/ui/toggle";
import { Separator } from "@/components/ui/separator";
import { Button } from "@/components/ui/button";
import { Sheet, SheetContent, SheetDescription, SheetTitle, SheetTrigger } from "@/components/ui/sheet";
import { cn } from "@/lib/utils";
import { PriceRangeInput } from "./price-range-input";

/** Price range and star chips. Local state only until spec 006. */
export function FiltersPanel({ idPrefix, children }: { idPrefix: string; children?: React.ReactNode }) {
  return (
    <form className="space-y-5" onSubmit={(e) => e.preventDefault()}>
      <section className="space-y-3">
        <h3 className="text-[15px] font-bold">Total price</h3>
        <PriceRangeInput idPrefix={`${idPrefix}-price`} />
      </section>
      <Separator />
      <section className="space-y-2">
        <h3 className="text-[15px] font-bold">Stars</h3>
        <div className="flex flex-wrap gap-2">
          {[5, 4, 3, 2, 1].map((n) => (
            <ToggleChip key={n} aria-label={`${n} stars`}>
              <Star className="fill-current" aria-hidden />
              {n}
            </ToggleChip>
          ))}
        </div>
      </section>
      {children}
    </form>
  );
}

export function FiltersSide() {
  return (
    <aside className="hidden w-[280px] shrink-0 lg:block" aria-labelledby="filters-heading">
      <div className="sticky top-4">
        <h2 id="filters-heading" className="sr-only">
          Filters
        </h2>
        <FiltersPanel idPrefix="side" />
      </div>
    </aside>
  );
}

export function FiltersSheet({ className, count }: { className?: string; count: number }) {
  return (
    <Sheet>
      <SheetTrigger asChild>
        <Button variant="outline" className={cn("lg:hidden", className)}>
          <SlidersHorizontal />
          Filters
        </Button>
      </SheetTrigger>
      <SheetContent>
        <SheetTitle className="mb-1 font-display text-xl font-bold">Filters</SheetTitle>
        <SheetDescription className="mb-4 text-sm text-muted-foreground">Narrow the results.</SheetDescription>
        <FiltersPanel idPrefix="sheet">
          <Button type="submit" className="w-full">
            Show {count} {count === 1 ? "hotel" : "hotels"}
          </Button>
        </FiltersPanel>
      </SheetContent>
    </Sheet>
  );
}
