import { SearchX, TriangleAlert } from "lucide-react";
import Link from "next/link";

import { PopularCities } from "@/components/roomlock/popular-cities";
import { EmptyState } from "@/components/roomlock/states";
import { Button } from "@/components/ui/button";
import { searchHotels } from "@/lib/api/hotels";
import { type Search, searchHref, type SearchValues } from "@/lib/search-url";

import { Announce } from "./announcer";
import { ResultsHeader, SearchError, SearchResults } from "./search-results";

/** R9's line for each field the API can reject: product words, never parameter names. */
export const INVALID_MESSAGES: Record<string, string> = {
  city: "Enter a city.",
  checkIn: "Pick dates from today onwards, for 1 to 30 nights.",
  checkOut: "Pick dates from today onwards, for 1 to 30 nights.",
  guests: "Choose 1 to 10 guests.",
  minPrice:
    "Check the price filter: use amounts like 1500 or 1500.50, with the minimum not above the maximum.",
  maxPrice:
    "Check the price filter: use amounts like 1500 or 1500.50, with the minimum not above the maximum.",
  stars: "Star filters go from 1 to 5.",
  sort: "Choose a sort order from the list.",
};
export const invalidMessage = (field: string) =>
  INVALID_MESSAGES[field] ?? "Check your search and try again.";
const FILTER_FIELDS = new Set(["minPrice", "maxPrice", "stars", "sort"]);

function ClearFilters({ values }: { values: SearchValues }) {
  const href = searchHref({
    city: values.city,
    checkIn: values.checkIn,
    checkOut: values.checkOut,
    guests: values.guests,
  });
  return (
    <Button variant="outline" asChild>
      <Link href={href}>Clear filters</Link>
    </Button>
  );
}

/**
 * The results area for a complete search (006 R8–R11): calls the API on the
 * server and picks the state. Rendered inside a Suspense boundary keyed by
 * the search URL, so the skeleton shows while this waits (R12).
 */
export async function Results({
  search,
  values,
  controls,
}: {
  search: Search;
  values: SearchValues;
  controls: React.ReactNode;
}) {
  const outcome = await searchHotels(search);
  const fallbackHeading = `Hotels in ${values.city}`;
  switch (outcome.kind) {
    case "ok": {
      const page = outcome.data;
      if (page.data.length > 0)
        return (
          <SearchResults
            first={page}
            search={search}
            guests={values.guests}
            controls={controls}
          />
        );
      const filtered = Boolean(
        values.minPrice || values.maxPrice || values.stars?.length
      );
      return (
        <>
          <ResultsHeader heading={fallbackHeading} controls={controls} />
          <Announce text="No hotels match" />
          <EmptyState
            icon={SearchX}
            title="No hotels match"
            help={
              filtered
                ? "Try loosening the price or star filters."
                : "Try other dates, or check the city's spelling."
            }
            action={filtered ? <ClearFilters values={values} /> : undefined}
          >
            {!filtered && <PopularCities now={new Date()} />}
          </EmptyState>
        </>
      );
    }
    case "invalid":
    case "not_found": {
      // not_found can't happen on /hotels; it reads as a search the API refused.
      const field = outcome.kind === "invalid" ? outcome.field : "";
      return (
        <>
          <ResultsHeader heading={fallbackHeading} controls={controls} />
          <Announce text="We couldn't run this search" />
          <EmptyState
            icon={TriangleAlert}
            title="We couldn't run this search"
            help={invalidMessage(field)}
            action={
              FILTER_FIELDS.has(field) ? (
                <ClearFilters values={values} />
              ) : undefined
            }
          />
        </>
      );
    }
    case "error":
      return (
        <>
          <Announce text="We couldn't load hotels" />
          <SearchError heading={fallbackHeading} controls={controls} />
        </>
      );
  }
}
