"use client";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import type { Sort } from "@/lib/search-url";

/** The sort order (006 R13): "Best rated" when the URL has none or an unknown one. */
export function SortSelect({
  value = "rating",
  onChange,
}: {
  value?: Sort;
  onChange?: (s: Sort) => void;
}) {
  return (
    // Keyed by the value, so a new URL (Back, Forward, a new search) shows its sort.
    <Select
      key={value}
      defaultValue={value}
      onValueChange={(v) => onChange?.(v as Sort)}
    >
      <SelectTrigger className="w-48" aria-label="Sort by">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value="rating">Best rated</SelectItem>
        <SelectItem value="price_asc">Price, low to high</SelectItem>
        <SelectItem value="price_desc">Price, high to low</SelectItem>
      </SelectContent>
    </Select>
  );
}
