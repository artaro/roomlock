"use client";
import { useRouter } from "next/navigation";

import {
  FiltersSheet,
  FiltersSide,
  type FilterValues,
} from "@/components/roomlock/filters-panel";
import { SortSelect } from "@/components/roomlock/sort-select";
import { searchHref, type SearchValues } from "@/lib/search-url";

// Filters and sort wired to the URL (006 R13). Each change is a new history
// entry and a new search from page 1. The page keys these by the canonical
// URL, so after Back or Forward they remount with the URL's values.

function useApply(values: SearchValues) {
  const router = useRouter();
  return (patch: Partial<SearchValues>) =>
    router.push(searchHref({ ...values, ...patch }), { scroll: false });
}

const filters = (v: SearchValues): FilterValues => ({
  minPrice: v.minPrice,
  maxPrice: v.maxPrice,
  stars: v.stars,
});

export function SideFilters({ values }: { values: SearchValues }) {
  const apply = useApply(values);
  return <FiltersSide initial={filters(values)} onApply={(f) => apply(f)} />;
}

export function RowControls({ values }: { values: SearchValues }) {
  const apply = useApply(values);
  return (
    <div className="flex items-center gap-2">
      <FiltersSheet initial={filters(values)} onApply={(f) => apply(f)} />
      <SortSelect
        value={values.sort ?? "rating"}
        onChange={(sort) => apply({ sort })}
      />
    </div>
  );
}
