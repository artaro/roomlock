"use client";
import { SlidersHorizontal, Star } from "lucide-react";
import { type ReactNode, useRef, useState } from "react";

import { Button } from "@/components/ui/button";
import { Separator } from "@/components/ui/separator";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetTitle,
  SheetTrigger,
} from "@/components/ui/sheet";
import { ToggleChip } from "@/components/ui/toggle";
import { validatePriceRange } from "@/lib/price-range";
import { cn } from "@/lib/utils";

import { PriceRangeInput } from "./price-range-input";

/** The filters as the controls hold them (006 R13). */
export type FilterValues = {
  minPrice?: string;
  maxPrice?: string;
  stars?: number[];
};

const sameStars = (a: number[] = [], b: number[] = []) =>
  a.length === b.length && a.every((x, i) => x === b[i]);
export const sameFilters = (a: FilterValues, b: FilterValues) =>
  (a.minPrice ?? "").trim() === (b.minPrice ?? "").trim() &&
  (a.maxPrice ?? "").trim() === (b.maxPrice ?? "").trim() &&
  sameStars(a.stars, b.stars);

/**
 * Price range and star chips, starting from `initial`. `onChange` hears every
 * edit; `onStars` and `onPriceCommit` fire when a chip toggles and when a
 * valid price range is committed (blur or Enter).
 */
export function FiltersPanel({
  idPrefix,
  initial = {},
  onChange,
  onStars,
  onPriceCommit,
  onSubmit,
  children,
}: {
  idPrefix: string;
  initial?: FilterValues;
  onChange?: (v: FilterValues) => void;
  onStars?: (stars: number[]) => void;
  onPriceCommit?: (min: string, max: string) => void;
  onSubmit?: () => void;
  children?: ReactNode;
}) {
  const values = useRef<FilterValues>(initial);
  const [stars, setStars] = useState<number[]>(initial.stars ?? []);
  const update = (patch: FilterValues) => {
    values.current = { ...values.current, ...patch };
    onChange?.(values.current);
  };
  const toggle = (n: number, on: boolean) => {
    const next = (on ? [...stars, n] : stars.filter((s) => s !== n)).sort(
      (a, b) => a - b
    );
    setStars(next);
    update({ stars: next });
    onStars?.(next);
  };
  return (
    <form
      className="space-y-5"
      onSubmit={(e) => {
        e.preventDefault();
        onSubmit?.();
      }}
    >
      <section className="space-y-3">
        <h3 className="text-[15px] font-bold">Total price</h3>
        <PriceRangeInput
          idPrefix={`${idPrefix}-price`}
          min={initial.minPrice}
          max={initial.maxPrice}
          onChange={(minPrice, maxPrice) => update({ minPrice, maxPrice })}
          onCommit={onPriceCommit}
        />
      </section>
      <Separator />
      <section className="space-y-2">
        <h3 className="text-[15px] font-bold">Stars</h3>
        <div className="flex flex-wrap gap-2">
          {[5, 4, 3, 2, 1].map((n) => (
            <ToggleChip
              key={n}
              aria-label={`${n} stars`}
              pressed={stars.includes(n)}
              onPressedChange={(on) => toggle(n, on)}
            >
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

/**
 * Desktop: each change applies at once (006 R13). Keyed by its starting
 * values, so a new URL (a new search, Back, Forward) remounts it with them.
 */
export function FiltersSide(props: {
  initial?: FilterValues;
  onApply?: (v: FilterValues) => void;
}) {
  return (
    <FiltersSideInner key={JSON.stringify(props.initial ?? {})} {...props} />
  );
}

function FiltersSideInner({
  initial,
  onApply,
}: {
  initial?: FilterValues;
  onApply?: (v: FilterValues) => void;
}) {
  const current = useRef<FilterValues>(initial ?? {});
  const apply = (patch: FilterValues) => {
    const next = { ...current.current, ...patch };
    if (sameFilters(next, current.current)) return;
    current.current = next;
    onApply?.(next);
  };
  return (
    <aside
      className="hidden w-[280px] shrink-0 lg:block"
      aria-labelledby="filters-heading"
    >
      <div className="sticky top-4">
        <h2 id="filters-heading" className="sr-only">
          Filters
        </h2>
        <FiltersPanel
          idPrefix="side"
          initial={initial}
          onStars={(stars) => apply({ stars })}
          onPriceCommit={(minPrice, maxPrice) => apply({ minPrice, maxPrice })}
        />
      </div>
    </aside>
  );
}

/**
 * Mobile: changes wait in the Sheet until "Show results" (006 R13). An
 * invalid price keeps it open; no change just closes it; any other close
 * discards the changes (the panel remounts from `initial` next time).
 */
export function FiltersSheet({
  className,
  initial = {},
  onApply,
}: {
  className?: string;
  initial?: FilterValues;
  onApply?: (v: FilterValues) => void;
}) {
  const [open, setOpen] = useState(false);
  const held = useRef<FilterValues>(initial);
  const onOpenChange = (next: boolean) => {
    if (next) held.current = initial;
    setOpen(next);
  };
  const submit = () => {
    const v = held.current;
    if (
      validatePriceRange(
        (v.minPrice ?? "").trim(),
        (v.maxPrice ?? "").trim()
      ) !== null
    )
      return; // the field shows the error
    setOpen(false);
    if (!sameFilters(v, initial)) onApply?.(v);
  };
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetTrigger asChild>
        <Button variant="outline" className={cn("lg:hidden", className)}>
          <SlidersHorizontal />
          Filters
        </Button>
      </SheetTrigger>
      <SheetContent>
        <SheetTitle className="font-display mb-1 text-xl font-bold">
          Filters
        </SheetTitle>
        <SheetDescription className="text-muted-foreground mb-4 text-sm">
          Narrow the results.
        </SheetDescription>
        <FiltersPanel
          idPrefix="sheet"
          initial={initial}
          onChange={(v) => (held.current = v)}
          onSubmit={submit}
        >
          <Button type="submit" className="w-full">
            Show results
          </Button>
        </FiltersPanel>
      </SheetContent>
    </Sheet>
  );
}
