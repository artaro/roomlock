import { SearchX, ServerCrash } from "lucide-react";
import type { Metadata } from "next";

import { FiltersSheet, FiltersSide } from "@/components/roomlock/filters-panel";
import { LoadingCards } from "@/components/roomlock/loading-cards";
import { ResultsList } from "@/components/roomlock/results-list";
import { SearchForm } from "@/components/roomlock/search-form";
import { SearchSummary } from "@/components/roomlock/search-summary";
import { SiteHeader } from "@/components/roomlock/site-header";
import { SortSelect } from "@/components/roomlock/sort-select";
import { EmptyState, ErrorState } from "@/components/roomlock/states";
import {
  MOCKUP_EARLIEST,
  SEARCH,
  SEARCH_VALUES,
  searchEmpty,
  searchLastPage,
  searchResults,
} from "@/fixtures/search";
import { mockupState, type SearchParams } from "@/lib/mockup-state";

// The search page mockup (spec 005 R8): every state from a fixture, by ?state=.
export const metadata: Metadata = {
  title: "Search mockup · Roomlock",
  robots: { index: false },
};

const STATES = ["results", "last-page", "loading", "empty", "error"] as const;

export default async function SearchMockup({
  searchParams,
}: {
  searchParams: SearchParams;
}) {
  const state = await mockupState(searchParams, STATES);
  let response = searchResults;
  if (state === "last-page") response = searchLastPage;
  else if (state === "empty") response = searchEmpty;
  const stays = response.meta.count === 1 ? "stay" : "stays";
  let heading = `${response.meta.count} ${stays} in ${SEARCH.city}`;
  if (state === "loading") heading = `Searching ${SEARCH.city}…`;
  else if (state === "error") heading = `Stays in ${SEARCH.city}`;
  return (
    <>
      <SiteHeader />
      <main
        className="mx-auto max-w-6xl space-y-6 px-4 py-6"
        data-state={state}
      >
        <div className="hidden md:block">
          <SearchForm earliest={MOCKUP_EARLIEST} initial={SEARCH_VALUES} />
        </div>
        <SearchSummary earliest={MOCKUP_EARLIEST} initial={SEARCH_VALUES} />
        <div className="flex gap-6">
          <FiltersSide />
          <section
            className="min-w-0 flex-1 space-y-4"
            aria-labelledby="results-heading"
          >
            <div className="flex flex-wrap items-center justify-between gap-3">
              <h1
                id="results-heading"
                className="font-display text-xl font-extrabold"
              >
                {heading}
              </h1>
              <div className="flex items-center gap-2">
                <FiltersSheet />
                <SortSelect />
              </div>
            </div>
            {state === "loading" && <LoadingCards />}
            {state === "empty" && (
              <EmptyState
                icon={SearchX}
                title="No hotels match"
                help="Try other dates, or loosen the price and star filters."
                action="Clear filters"
              />
            )}
            {state === "error" && (
              <ErrorState
                icon={ServerCrash}
                title="We couldn't load hotels"
                help="Something went wrong on our side. Your search is kept."
                action="Try again"
              />
            )}
            {(state === "results" || state === "last-page") && (
              <ResultsList response={response} />
            )}
          </section>
        </div>
      </main>
    </>
  );
}
