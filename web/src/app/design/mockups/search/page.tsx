import type { Metadata } from "next";
import { SearchX, ServerCrash } from "lucide-react";
import { SiteHeader } from "@/components/roomlock/site-header";
import { SearchForm } from "@/components/roomlock/search-form";
import { SearchSummary } from "@/components/roomlock/search-summary";
import { FiltersSheet, FiltersSide } from "@/components/roomlock/filters-panel";
import { SortSelect } from "@/components/roomlock/sort-select";
import { ResultsList } from "@/components/roomlock/results-list";
import { EmptyState, ErrorState } from "@/components/roomlock/states";
import { Card } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { MOCKUP_EARLIEST, SEARCH, SEARCH_VALUES, searchEmpty, searchLastPage, searchResults } from "@/fixtures/search";
import { mockupState, type SearchParams } from "@/lib/mockup-state";

// The search page mockup (spec 005 R8): every state from a fixture, by ?state=.
export const metadata: Metadata = { title: "Search mockup · Roomlock", robots: { index: false } };

const STATES = ["results", "last-page", "loading", "empty", "error"] as const;

function LoadingCards() {
  return (
    <div className="space-y-3" role="status" aria-busy="true" aria-label="Loading hotels">
      {[0, 1, 2].map((i) => (
        <Card key={i} className="flex flex-col overflow-hidden sm:flex-row">
          <Skeleton className="aspect-[16/9] rounded-none sm:aspect-auto sm:w-56" />
          <div className="flex-1 space-y-2 p-4"><Skeleton className="h-5 w-48" /><Skeleton className="h-4 w-32" /><Skeleton className="h-6 w-28" /></div>
          <div className="space-y-2 p-4 sm:flex sm:flex-col sm:items-end"><Skeleton className="h-6 w-24" /><Skeleton className="h-11 w-28" /></div>
        </Card>
      ))}
    </div>
  );
}

export default async function SearchMockup({ searchParams }: { searchParams: SearchParams }) {
  const state = await mockupState(searchParams, STATES);
  const response = state === "last-page" ? searchLastPage : state === "empty" ? searchEmpty : searchResults;
  const heading =
    state === "loading" ? `Searching ${SEARCH.city}…`
    : state === "error" ? `Stays in ${SEARCH.city}`
    : `${response.meta.count} ${response.meta.count === 1 ? "stay" : "stays"} in ${SEARCH.city}`;
  return (
    <>
      <SiteHeader />
      <main className="mx-auto max-w-6xl space-y-6 px-4 py-6" data-state={state}>
        <div className="hidden md:block"><SearchForm earliest={MOCKUP_EARLIEST} initial={SEARCH_VALUES} /></div>
        <SearchSummary earliest={MOCKUP_EARLIEST} initial={SEARCH_VALUES} />
        <div className="flex gap-6">
          <FiltersSide />
          <section className="min-w-0 flex-1 space-y-4" aria-labelledby="results-heading">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <h1 id="results-heading" className="font-display text-xl font-extrabold">{heading}</h1>
              <div className="flex items-center gap-2">
                <FiltersSheet />
                <SortSelect />
              </div>
            </div>
            {state === "loading" && <LoadingCards />}
            {state === "empty" && <EmptyState icon={SearchX} title="No hotels match" help="Try other dates, or loosen the price and star filters." action="Clear filters" />}
            {state === "error" && <ErrorState icon={ServerCrash} title="We couldn't load hotels" help="Something went wrong on our side. Your search is kept." action="Try again" />}
            {(state === "results" || state === "last-page") && <ResultsList response={response} />}
          </section>
        </div>
      </main>
    </>
  );
}
