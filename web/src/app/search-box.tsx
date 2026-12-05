"use client";
import { useRouter } from "next/navigation";

import {
  SearchForm,
  type SearchFormValues,
} from "@/components/roomlock/search-form";
import { SearchSummary } from "@/components/roomlock/search-summary";
import { searchHref, type SearchValues } from "@/lib/search-url";

/**
 * The search form wired to the URL (006 R7): a valid search navigates to the
 * canonical search URL, keeping the current filters and sort. Desktop shows
 * the form; below md the summary pill opens it in a Sheet (`summary`).
 */
export function SearchBox({
  values,
  summary = false,
}: {
  values: SearchValues;
  summary?: boolean;
}) {
  const router = useRouter();
  const initial: SearchFormValues = {
    city: values.city,
    checkIn: values.checkIn,
    checkOut: values.checkOut,
    guests: values.guests,
  };
  const onSearch = (v: Required<SearchFormValues>) =>
    router.push(searchHref({ ...values, ...v }));
  if (!summary) return <SearchForm initial={initial} onSearch={onSearch} />;
  return (
    <>
      <div className="hidden md:block">
        <SearchForm initial={initial} onSearch={onSearch} />
      </div>
      <SearchSummary initial={initial} onSearch={onSearch} />
    </>
  );
}
