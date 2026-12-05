import type { Metadata } from "next";
import { SearchX, ServerCrash } from "lucide-react";
import { SiteHeader } from "@/components/roomlock/site-header";
import { SearchForm } from "@/components/roomlock/search-form";
import { SearchSummary } from "@/components/roomlock/search-summary";
import { FiltersSheet, FiltersSide } from "@/components/roomlock/filters-panel";
import { SortSelect } from "@/components/roomlock/sort-select";
import { HotelCard } from "@/components/roomlock/hotel-card";
import { EmptyState, ErrorState } from "@/components/roomlock/states";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { searchResults } from "@/fixtures/search";

export const metadata: Metadata = { title: "Search mockup · Roomlock", robots: { index: false } };
const STATES = ["results", "last-page", "loading", "empty", "error"] as const;
type Sp = Promise<Record<string, string | string[] | undefined>>;
const first = (v: string | string[] | undefined) => (Array.isArray(v) ? v[0] : v);

export default async function SearchMockup({ searchParams }: { searchParams: Sp }) {
  const sp = await searchParams;
  const raw = first(sp.state);
  const state = (STATES as readonly string[]).includes(raw ?? "") ? raw! : "results";
  const open = first(sp.open);
  const { data, meta } = searchResults;
  return (
    <>
      <SiteHeader />
      <main className="mx-auto max-w-6xl space-y-6 px-4 py-6">
        <div className="hidden md:block"><SearchForm openDates={open === "dates"} /></div>
        <SearchSummary defaultOpen={open === "search"} />
        <div className="flex gap-6">
          <FiltersSide />
          <section className="min-w-0 flex-1 space-y-4" aria-labelledby="results-heading">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <h1 id="results-heading" className="text-xl font-semibold">
                {state === "loading" ? "Searching Bangkok…" : state === "empty" ? "Bangkok" : `${data.length} stays in Bangkok`}
              </h1>
              <div className="flex items-center gap-2">
                <FiltersSheet defaultOpen={open === "filters"} />
                <SortSelect defaultOpen={open === "sort"} />
              </div>
            </div>
            {state === "loading" && Array.from({ length: 3 }).map((_, i) => (
              <Card key={i} className="flex flex-col overflow-hidden sm:flex-row" aria-hidden>
                <Skeleton className="aspect-[16/9] rounded-none sm:aspect-auto sm:w-56" />
                <div className="flex-1 space-y-2 p-4"><Skeleton className="h-5 w-56" /><Skeleton className="h-4 w-32" /><Skeleton className="h-6 w-28" /></div>
                <div className="space-y-2 p-4 sm:flex sm:flex-col sm:items-end"><Skeleton className="h-6 w-24" /><Skeleton className="h-11 w-28" /></div>
              </Card>
            ))}
            {state === "empty" && <EmptyState icon={SearchX} title="No hotels match" help="Try other dates, or loosen the price and star filters." action="Clear filters" />}
            {state === "error" && <ErrorState icon={ServerCrash} title="We couldn't load hotels" help="Something went wrong on our side. Your search is kept." action="Try again" />}
            {(state === "results" || state === "last-page") && (
              <>
                <ul className="space-y-3">{data.map((h) => <li key={h.id}><HotelCard hotel={h} nights={meta.nights!} /></li>)}</ul>
                {state === "results" && <div className="flex justify-center pt-2"><Button variant="outline">Load more</Button></div>}
              </>
            )}
          </section>
        </div>
      </main>
    </>
  );
}
