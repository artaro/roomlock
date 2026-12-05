"use client";
import { SlidersHorizontal } from "lucide-react";
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import { Separator } from "@/components/ui/separator";
import { Button } from "@/components/ui/button";
import { Sheet, SheetContent, SheetDescription, SheetTitle, SheetTrigger } from "@/components/ui/sheet";
import { PriceRangeInput } from "./price-range-input";
import { Stars } from "./rating";

function Filters({ idPrefix }: { idPrefix: string }) {
  return (
    <div className="space-y-5">
      <section className="space-y-3">
        <h3 className="text-sm font-semibold">Total price</h3>
        <PriceRangeInput idPrefix={`${idPrefix}-price`} min="2000" />
      </section>
      <Separator />
      <section className="space-y-2">
        <h3 className="text-sm font-semibold">Star rating</h3>
        {[5, 4, 3, 2, 1].map((n) => (
          <div key={n} className="flex min-h-8 items-center gap-3">
            <Checkbox id={`${idPrefix}-s${n}`} defaultChecked={n >= 4} />
            <Label htmlFor={`${idPrefix}-s${n}`} className="flex items-center gap-2 font-normal"><Stars n={n} /><span className="sr-only">{n} stars</span></Label>
          </div>
        ))}
      </section>
    </div>
  );
}

export function FiltersSide() {
  return (
    <aside className="hidden w-[280px] shrink-0 lg:block">
      <div className="sticky top-4 rounded-xl border bg-card p-4">
        <h2 className="mb-4 font-semibold">Filters</h2>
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
        <SheetTitle className="mb-1 text-lg font-semibold">Filters</SheetTitle>
        <SheetDescription className="mb-4 text-sm text-muted-foreground">Narrow the results.</SheetDescription>
        <Filters idPrefix="sheet" />
        <Button className="mt-6 w-full">Show 4 hotels</Button>
      </SheetContent>
    </Sheet>
  );
}
