"use client";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";

export function SortSelect() {
  return (
    <Select defaultValue="rating">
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
