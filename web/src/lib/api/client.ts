import "server-only";

import createClient from "openapi-fetch";

import type { DetailResponse, SearchResponse } from "@/fixtures/types";
import type { Search, Stay } from "@/lib/search-url";

import type { paths } from "./schema";

// The only way the web talks to the API (spec 006 R2, R3). It runs on the
// Next server only: `server-only` makes the build fail if a client component
// imports it, so the API's address never reaches the browser.

/** Every API call ends in exactly one of these (R3). */
export type Outcome<T> =
  | { kind: "ok"; data: T }
  | { kind: "invalid"; field: string; message: string }
  | { kind: "not_found" }
  | { kind: "error" };

type Env = Record<string, string | undefined>;
type Log = (line: Record<string, unknown>) => void;
const defaultLog: Log = (line) => console.error(JSON.stringify(line));

export const DEFAULT_TIMEOUT_MS = 5000;

/** A search as the API wants it: the URL's strings, plus a cursor for Load more. */
export type SearchQuery = Search & { cursor?: string };

/**
 * The API functions, bound to an environment, a fetch and a logger, so unit
 * tests can pass fakes. Pages use the default instance below.
 */
export function makeApi(
  env: Env = process.env,
  fetchImpl: typeof fetch = (...a) => fetch(...a),
  log: Log = defaultLog
) {
  function client() {
    const baseUrl =
      env.API_URL ||
      (env.NODE_ENV === "production" ? undefined : "http://localhost:8080");
    if (!baseUrl) return null;
    return createClient<paths>({
      baseUrl,
      fetch: fetchImpl,
      // stars=4,5: the contract's form style without explode.
      querySerializer: { array: { style: "form", explode: false } },
    });
  }
  const timeoutMs = () => {
    const n = Number(env.API_TIMEOUT_MS);
    return Number.isFinite(n) && n > 0 ? n : DEFAULT_TIMEOUT_MS;
  };

  /** Runs one call and maps its response to an Outcome (R3). Never throws. */
  async function call<T>(
    operation: string,
    run: (
      c: NonNullable<ReturnType<typeof client>>,
      init: { cache: RequestCache; signal: AbortSignal }
    ) => Promise<{ data?: unknown; error?: unknown; response: Response }>
  ): Promise<Outcome<T>> {
    const start = Date.now();
    const done = (o: Outcome<T>, detail: Record<string, unknown>) => {
      if (o.kind === "error" || o.kind === "invalid")
        log({
          msg: "api call failed",
          operation,
          ...detail,
          duration_ms: Date.now() - start,
        });
      return o;
    };
    const c = client();
    if (!c) return done({ kind: "error" }, { error: "API_URL is not set" });
    try {
      const { data, error, response } = await run(c, {
        cache: "no-store",
        signal: AbortSignal.timeout(timeoutMs()),
      });
      const status = response.status;
      if (status === 200 && data !== undefined)
        return done({ kind: "ok", data: data as T }, { status });
      if (status === 404) return done({ kind: "not_found" }, { status });
      if (status === 400 && isErrorBody(error)) {
        return done(
          {
            kind: "invalid",
            field: error.details?.field ?? "",
            message: error.details?.message ?? "",
          },
          { status }
        );
      }
      return done({ kind: "error" }, { status });
    } catch (e) {
      // Network failure, the timeout, or a 200 whose body isn't JSON.
      // DOMException (the timeout) isn't always an Error subclass across realms, so read its name.
      const name =
        typeof e === "object" &&
        e !== null &&
        typeof (e as { name?: unknown }).name === "string"
          ? (e as { name: string }).name
          : "unknown";
      return done({ kind: "error" }, { error: name });
    }
  }

  function searchHotels(q: SearchQuery): Promise<Outcome<SearchResponse>> {
    return call("searchHotels", (c, init) =>
      c.GET("/hotels", {
        ...init,
        params: {
          // The URL's strings are forwarded unchanged so the API validates them
          // (R4); the generated types say number for guests and stars.
          query: {
            city: q.city ?? "",
            checkIn: q.checkIn ?? "",
            checkOut: q.checkOut ?? "",
            guests: q.guests as unknown as number | undefined,
            minPrice: q.minPrice,
            maxPrice: q.maxPrice,
            stars: q.stars as unknown as number[] | undefined,
            sort: q.sort as "rating" | undefined,
            cursor: q.cursor,
          },
        },
      })
    );
  }

  function getHotel(id: string, stay: Stay): Promise<Outcome<DetailResponse>> {
    return call("getHotel", (c, init) =>
      c.GET("/hotels/{id}", {
        ...init,
        // id is a string that matched HOTEL_ID; forwarded as the URL gave it.
        params: {
          path: { id: id as unknown as number },
          query: {
            checkIn: stay.checkIn,
            checkOut: stay.checkOut,
            guests: stay.guests as unknown as number | undefined,
          },
        },
      })
    );
  }

  return { searchHotels, getHotel };
}

function isErrorBody(
  e: unknown
): e is { error: string; details?: { field?: string; message?: string } } {
  return (
    typeof e === "object" &&
    e !== null &&
    typeof (e as { error?: unknown }).error === "string"
  );
}
