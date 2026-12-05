import { GUESTS_MAX, GUESTS_MIN } from "./limits";

// The search and hotel page URLs (spec 006 R4, R15). Reading keeps the URL's
// values as strings, so the API sees exactly what the URL said and stays the
// only validator; writing produces one canonical URL per search.

export type RawParams = Record<string, string | string[] | undefined>;

export const SORTS = ["rating", "price_asc", "price_desc"] as const;
export type Sort = (typeof SORTS)[number];

/** A search as read from the URL. Absent parameters are undefined, never "". */
export type Search = {
  city?: string;
  checkIn?: string;
  checkOut?: string;
  guests?: string;
  minPrice?: string;
  maxPrice?: string;
  /** Split on commas, as given: "4,x" is ["4", "x"], so the API can reject it. */
  stars?: string[];
  sort?: string;
};

/** A hotel page's stay as read from the URL. */
export type Stay = { checkIn?: string; checkOut?: string; guests?: string };

/** First value of a parameter; empty counts as absent (R4, as the API's 003 R13). */
export function first(params: RawParams, name: string): string | undefined {
  const raw = params[name];
  const v = Array.isArray(raw) ? raw[0] : raw;
  return v === undefined || v === "" ? undefined : v;
}

export function readSearch(params: RawParams): Search {
  const city = first(params, "city")?.trim();
  const stars = first(params, "stars");
  return {
    city: city === "" ? undefined : city,
    checkIn: first(params, "checkIn"),
    checkOut: first(params, "checkOut"),
    guests: first(params, "guests"),
    minPrice: first(params, "minPrice"),
    maxPrice: first(params, "maxPrice"),
    stars: stars === undefined ? undefined : stars.split(","),
    sort: first(params, "sort"),
  };
}

export function readStay(params: RawParams): Stay {
  return {
    checkIn: first(params, "checkIn"),
    checkOut: first(params, "checkOut"),
    guests: first(params, "guests"),
  };
}

/** Whether a search has what the API requires (R5). */
export const isComplete = (s: Search) =>
  s.city !== undefined && s.checkIn !== undefined && s.checkOut !== undefined;

/** The URL's guests when it is a whole number from 1 to 10, else 1 (R7, R15). */
export function guestsOrDefault(guests: string | undefined): number {
  const n =
    guests !== undefined && /^\d{1,2}$/.test(guests) ? Number(guests) : NaN;
  return n >= GUESTS_MIN && n <= GUESTS_MAX ? n : GUESTS_MIN;
}

/** Star values the chips can show: whole numbers 1 to 5, ascending, once each (R13). */
export function validStars(stars: string[] | undefined): number[] {
  const ok = (stars ?? []).filter((s) => /^[1-5]$/.test(s)).map(Number);
  return [...new Set(ok)].sort((a, b) => a - b);
}

/** A search the UI produces: the values its controls hold. */
export type SearchValues = {
  city: string;
  checkIn?: string;
  checkOut?: string;
  guests: number;
  minPrice?: string;
  maxPrice?: string;
  stars?: number[];
  sort?: Sort;
};

/** The canonical search URL (R4): fixed order, guests always, default sort and empty values left out. */
export function searchHref(v: SearchValues): string {
  const q = new URLSearchParams();
  q.set("city", v.city.trim());
  if (v.checkIn) q.set("checkIn", v.checkIn);
  if (v.checkOut) q.set("checkOut", v.checkOut);
  q.set("guests", String(v.guests));
  if (v.minPrice?.trim()) q.set("minPrice", v.minPrice.trim());
  if (v.maxPrice?.trim()) q.set("maxPrice", v.maxPrice.trim());
  const stars = [...new Set(v.stars ?? [])].sort((a, b) => a - b);
  if (stars.length) q.set("stars", stars.join(","));
  if (v.sort && v.sort !== "rating") q.set("sort", v.sort);
  // URLSearchParams writes "," as %2C; the contract's form style uses a bare comma.
  return `/search?${q.toString().replaceAll("%2C", ",")}`;
}

/** The values a search URL's controls show (R7, R13): what searchHref would write back. */
export function searchValues(s: Search): SearchValues {
  const stars = validStars(s.stars);
  return {
    city: s.city ?? "",
    checkIn: s.checkIn,
    checkOut: s.checkOut,
    guests: guestsOrDefault(s.guests),
    minPrice: s.minPrice,
    maxPrice: s.maxPrice,
    stars: stars.length ? stars : undefined,
    sort: (SORTS as readonly string[]).includes(s.sort ?? "")
      ? (s.sort as Sort)
      : undefined,
  };
}

/** A hotel page URL (R8 card links, R19, R20). */
export function hotelHref(
  id: number | string,
  stay: { checkIn?: string; checkOut?: string; guests: number }
): string {
  const q = new URLSearchParams();
  if (stay.checkIn && stay.checkOut) {
    q.set("checkIn", stay.checkIn);
    q.set("checkOut", stay.checkOut);
  }
  q.set("guests", String(stay.guests));
  return `/hotels/${id}?${q.toString()}`;
}

/** The hotel id pattern: anything else is not found without an API call (R16, as 004 R3). */
export const HOTEL_ID = /^[1-9]\d{0,18}$/;
