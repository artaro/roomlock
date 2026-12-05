"use client";
import { SlidersHorizontal } from "lucide-react";
import { Star } from "lucide-react";
import { ToggleChip } from "@/components/ui/toggle";
import { Separator } from "@/components/ui/separator";
import { Button } from "@/components/ui/button";
import { Sheet, SheetContent, SheetDescription, SheetTitle, SheetTrigger } from "@/components/ui/sheet";
import { PriceRangeInput } from "./price-range-input";

function Filters({ idPrefix }: { idPrefix: string }) {
  return (
    <div className="space-y-5">
      <section className="space-y-3">
        <h3 className="text-[15px] font-bold">Total price</h3>
        <PriceRangeInput idPrefix={`${idPrefix}-price`} min="2000" />
      </section>
      <Separator />
      <section className="space-y-2">
        <h3 className="text-[15px] font-bold">Stars</h3>
        <div className="flex flex-wrap gap-2">
          {[5, 4, 3, 2, 1].map((n) => (
            <ToggleChip key={n} defaultPressed={n >= 4} aria-label={`${n} stars`}><Star className="fill-current" aria-hidden />{n}</ToggleChip>
          ))}
        </div>
      </section>
    </div>
  );
}

export function FiltersSide() {
  return (
    <aside className="hidden w-[280px] shrink-0 lg:block">
      <div className="sticky top-4">
        <h2 className="sr-only">Filters</h2>
        <Filters idPrefix="side" />
      </div>
    </aside>
  );
}

export function FiltersSheet({ defaultOpen }: { defaultOpen?: boolean }) {
  return (
    <Sheet defaultOpen={defaultOpen}>
      <SheetTrigger asChild><Button variant="outline" className="lg:hidden"><SlidersHorizontal />Filters</Button></SheetTrigger>
      <SheetContent>
        <SheetTitle className="mb-1 font-display text-xl font-bold">Filters</SheetTitle>
        <SheetDescription className="mb-4 text-sm text-muted-foreground">Narrow the results.</SheetDescription>
        <Filters idPrefix="sheet" />
        <Button className="mt-6 w-full">Show 4 hotels</Button>
      </SheetContent>
    </Sheet>
  );
}
