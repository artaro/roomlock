import type { Metadata } from "next";
import { Suspense } from "react";

import { AccountArea } from "@/components/roomlock/account-area";
import { LoadingCards } from "@/components/roomlock/loading-cards";
import { PopularCities } from "@/components/roomlock/popular-cities";
import { SiteHeader } from "@/components/roomlock/site-header";
import { pathWithQuery } from "@/lib/safe-next";
import {
  isComplete,
  type RawParams,
  readSearch,
  searchHref,
  searchValues,
} from "@/lib/search-url";

import { SearchBox } from "../search-box";
import { Announcer } from "./announcer";
import { RowControls, SideFilters } from "./controls";
import { Results } from "./results";
import { ResultsHeader } from "./search-results";

type Props = { searchParams: Promise<RawParams> };

export async function generateMetadata({
  searchParams,
}: Props): Promise<Metadata> {
  const s = readSearch(await searchParams);
  return {
    title: s.city ? `Hotels in ${s.city} · Roomlock` : "Search · Roomlock",
  };
}

/**
 * The search page (spec 006). The URL is the search: the header, form and
 * filters render at once, and the results stream in behind a skeleton.
 */
export default async function SearchPage({ searchParams }: Props) {
  const raw = await searchParams;
  const search = readSearch(raw);
  const values = searchValues(search);
  // The canonical URL keys everything that holds state, so a new search,
  // Back or Forward remounts it with the URL's values (R12, R13, R14).
  const key = searchHref(values) + "#" + JSON.stringify(search);
  const complete = isComplete(search);
  const controls = <RowControls key={key} values={values} />;
  return (
    <Announcer>
      <SiteHeader
        homeHref="/"
        account={<AccountArea here={pathWithQuery("/search", raw)} />}
      />
      <main
        className="mx-auto max-w-6xl space-y-6 px-4 py-6"
        data-state={complete ? undefined : "start"}
      >
        <SearchBox key={key} values={values} summary />
        {!complete ? (
          <section
            className="space-y-6 py-6 text-center"
            aria-labelledby="start-heading"
          >
            <h1
              id="start-heading"
              className="font-display text-2xl font-extrabold"
            >
              Where to next?
            </h1>
            <p className="text-muted-foreground">
              Pick a city and dates to see hotels.
            </p>
            <PopularCities now={new Date()} />
          </section>
        ) : (
          <div className="flex gap-6">
            <SideFilters key={key} values={values} />
            <section
              className="min-w-0 flex-1 space-y-4"
              aria-labelledby="results-heading"
            >
              <Suspense
                key={key}
                fallback={
                  <>
                    <ResultsHeader
                      heading={`Searching ${values.city}…`}
                      controls={controls}
                    />
                    <LoadingCards />
                  </>
                }
              >
                <Results search={search} values={values} controls={controls} />
              </Suspense>
            </section>
          </div>
        )}
      </main>
    </Announcer>
  );
}
