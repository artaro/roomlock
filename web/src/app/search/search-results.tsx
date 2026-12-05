"use client";
import { ServerCrash } from "lucide-react";
import { useRouter } from "next/navigation";
import {
  type ReactNode,
  useEffect,
  useRef,
  useState,
  useTransition,
} from "react";

import { HotelCard } from "@/components/roomlock/hotel-card";
import { LoadingCards } from "@/components/roomlock/loading-cards";
import { ErrorState } from "@/components/roomlock/states";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import type { HotelSummary, SearchResponse } from "@/fixtures/types";
import { hotelHref, type Search } from "@/lib/search-url";

import { loadMore } from "./actions";
import { Announce } from "./announcer";

/** "12 hotels in Bangkok", or "20+ hotels in Bangkok" while more pages exist (006 R8). */
export function resultsHeading(n: number, more: boolean, city: string): string {
  return `${n}${more ? "+" : ""} ${n === 1 && !more ? "hotel" : "hotels"} in ${city}`;
}

/** The heading row: the h1 on the left, the filters button and sort on the right. */
export function ResultsHeader({
  heading,
  controls,
}: {
  heading: string;
  controls: ReactNode;
}) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-3">
      <h1 id="results-heading" className="font-display text-xl font-extrabold">
        {heading}
      </h1>
      {controls}
    </div>
  );
}

/**
 * The results with Load more (006 R8, R14). Pages are appended in the
 * browser; the page keys this by the search URL, so a new search drops them.
 */
export function SearchResults({
  first,
  search,
  guests,
  controls,
}: {
  first: SearchResponse;
  search: Search;
  guests: number;
  controls: ReactNode;
}) {
  const [hotels, setHotels] = useState<HotelSummary[]>(first.data);
  const [cursor, setCursor] = useState<string | null>(first.meta.nextCursor);
  const [pending, setPending] = useState(false);
  const [failed, setFailed] = useState(false);
  const [focusIndex, setFocusIndex] = useState<number | null>(null);
  const busy = useRef(false);
  const firstNew = useRef<HTMLAnchorElement>(null);

  useEffect(() => {
    if (focusIndex !== null) firstNew.current?.focus();
  }, [focusIndex]);

  const more = async () => {
    if (busy.current || cursor === null) return; // a double click loads one page
    busy.current = true;
    setPending(true);
    setFailed(false);
    try {
      const outcome = await loadMore(search, cursor);
      if (outcome.kind !== "ok") throw new Error(outcome.kind);
      setFocusIndex(hotels.length);
      setHotels((h) => [...h, ...outcome.data.data]);
      setCursor(outcome.data.meta.nextCursor);
    } catch {
      setFailed(true); // the hotels already shown stay
    } finally {
      busy.current = false;
      setPending(false);
    }
  };

  const heading = resultsHeading(
    hotels.length,
    cursor !== null,
    first.data[0].city
  );
  const stay = { checkIn: search.checkIn, checkOut: search.checkOut, guests };
  return (
    <>
      <ResultsHeader heading={heading} controls={controls} />
      <Announce text={heading} />
      <ul className="space-y-3">
        {hotels.map((h, i) => (
          <li key={h.id}>
            <HotelCard
              hotel={h}
              nights={first.meta.nights}
              href={hotelHref(h.id, stay)}
              linkRef={i === focusIndex ? firstNew : undefined}
            />
          </li>
        ))}
      </ul>
      {failed && (
        <Alert
          variant="destructive"
          className="flex flex-wrap items-center justify-between gap-3"
        >
          <span>We couldn&apos;t load more hotels.</span>
          <Button variant="outline" size="sm" onClick={more}>
            Try again
          </Button>
        </Alert>
      )}
      {cursor !== null && !failed && (
        <div className="flex justify-center pt-2">
          <Button variant="outline" onClick={more} loading={pending}>
            Load more
          </Button>
        </div>
      )}
    </>
  );
}

/**
 * The error state (006 R11). Try again refreshes the same URL in a
 * transition; a boundary that already showed content doesn't fall back
 * during a transition, so this swaps itself to the skeleton while pending.
 */
export function SearchError({
  heading,
  controls,
}: {
  heading: string;
  controls: ReactNode;
}) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();
  return (
    <>
      <ResultsHeader heading={heading} controls={controls} />
      {pending ? (
        <LoadingCards />
      ) : (
        <ErrorState
          icon={ServerCrash}
          title="We couldn't load hotels"
          help="Something went wrong on our side. Your search is kept."
          action={
            <Button onClick={() => startTransition(() => router.refresh())}>
              Try again
            </Button>
          }
        />
      )}
    </>
  );
}
