"use client";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
export function SortSelect({ defaultOpen }: { defaultOpen?: boolean }) {
  return (
    <Select defaultValue="rating" defaultOpen={defaultOpen}>
      <SelectTrigger className="w-48" aria-label="Sort by"><SelectValue /></SelectTrigger>
      <SelectContent>
        <SelectItem value="rating">Best rated</SelectItem>
        <SelectItem value="price-asc">Price low to high</SelectItem>
        <SelectItem value="price-desc">Price high to low</SelectItem>
      </SelectContent>
    </Select>
  );
}
