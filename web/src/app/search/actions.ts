"use server";
import type { SearchResponse } from "@/fixtures/types";
import type { Outcome } from "@/lib/api/client";
import { searchHotels } from "@/lib/api/hotels";
import type { Search } from "@/lib/search-url";

const MAX_CURSOR = 256;
const str = (v: unknown) => (typeof v === "string" ? v : undefined);

/**
 * The next page of a search (006 R14). A Server Action is a public POST
 * endpoint, so it trusts nothing it is sent: it copies only the search
 * parameters of R4 (never spreading the argument, so `limit` or `minRating`
 * can't ride along) and checks the cursor before calling the API.
 */
export async function loadMore(
  search: Search,
  cursor: string
): Promise<Outcome<SearchResponse>> {
  if (typeof cursor !== "string" || cursor === "" || cursor.length > MAX_CURSOR)
    return { kind: "error" };
  const s = (search ?? {}) as Record<string, unknown>;
  const stars =
    Array.isArray(s.stars) && s.stars.every((x) => typeof x === "string")
      ? (s.stars as string[])
      : undefined;
  return searchHotels({
    city: str(s.city),
    checkIn: str(s.checkIn),
    checkOut: str(s.checkOut),
    guests: str(s.guests),
    minPrice: str(s.minPrice),
    maxPrice: str(s.maxPrice),
    stars,
    sort: str(s.sort),
    cursor,
  });
}
