import "server-only";

import { cache } from "react";

import type { DetailResponse, SearchResponse } from "@/fixtures/types";

import { makeApi, type Outcome, type SearchQuery } from "./client";

// What the pages call (spec 006). API_URL and API_TIMEOUT_MS are read from
// process.env on every call, so `next start` picks them up at run time.
const api = makeApi();

export function searchHotels(q: SearchQuery): Promise<Outcome<SearchResponse>> {
  return api.searchHotels(q);
}

export type HotelLoad = {
  outcome: Outcome<DetailResponse>;
  staleLink: boolean;
};

const STAY_FIELDS = ["checkIn", "checkOut", "guests"];

/**
 * One hotel for one render (R15, R17). React's cache() compares arguments by
 * identity, so this takes only strings: the page and generateMetadata calling
 * it with the same values share one result. When the API rejects the link's
 * dates or guests, it asks once more without them (R17).
 */
export const loadHotel = cache(
  async (
    id: string,
    checkIn?: string,
    checkOut?: string,
    guests?: string
  ): Promise<HotelLoad> => {
    const outcome = await api.getHotel(id, { checkIn, checkOut, guests });
    if (outcome.kind === "invalid" && STAY_FIELDS.includes(outcome.field)) {
      return { outcome: await api.getHotel(id, {}), staleLink: true };
    }
    return { outcome, staleLink: false };
  }
);
