import "server-only";

import { context, propagation, trace } from "@opentelemetry/api";
import createClient from "openapi-fetch";

import type { DetailResponse, SearchResponse } from "@/fixtures/types";
import type { Search, Stay } from "@/lib/search-url";

import type { paths } from "./schema";

// The only way the web talks to the API (spec 006 R2, R3). It runs on the
// Next server only: `server-only` makes the build fail if a client component
// imports it, so the API's address never reaches the browser.

/**
 * Every API call ends in exactly one of these (006 R3), so a page switches on
 * the answer instead of on status numbers. Spec 011 section 6.2 added the
 * cases for accounts and bookings, spec 021 the one for sign-in limits, spec
 * 016 the one for admins only.
 */
export type Outcome<T> =
  | { kind: "ok"; status: 200 | 201 | 202 | 204; data: T }
  | { kind: "invalid"; field: string; message: string } // 400
  | { kind: "unauthorized" } // 401
  | { kind: "declined"; message: string } // 402
  | { kind: "forbidden" } // 403
  | { kind: "not_found" } // 404
  | { kind: "conflict"; code: string; message?: string } // 409
  | { kind: "rate_limited" } // 429
  | { kind: "error" }; // 500, timeout, network, anything else

/** Per-call options for authenticated calls (spec 011 R1). */
export type CallOptions = {
  /** The browser's roomlock_session token, from readSession() only. */
  session?: string;
  /** The visitor's address as Traefik sent it; for signUp, logIn (021 R7) and recordExposure (016 R6) only. */
  clientAddress?: string;
  /** Sees the raw response, e.g. to relay its Set-Cookie (011 R2). */
  onResponse?: (r: Response) => void;
  /** Overrides API_TIMEOUT_MS, e.g. for payment and cancel (011 R12). */
  timeoutMs?: number;
};

const OK_STATUSES = [200, 201, 202, 204] as const;
type OkStatus = (typeof OK_STATUSES)[number];
const isOk = (s: number): s is OkStatus =>
  (OK_STATUSES as readonly number[]).includes(s);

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
      init: {
        cache: RequestCache;
        signal: AbortSignal;
        headers?: Record<string, string>;
      }
    ) => Promise<{ data?: unknown; error?: unknown; response: Response }>,
    opts: CallOptions = {}
  ): Promise<Outcome<T>> {
    const start = Date.now();
    // The API continues the page's trace, so both logs have one ID (014 R7).
    const traceHeaders: Record<string, string> = {};
    propagation.inject(context.active(), traceHeaders);
    const requestId = trace.getSpanContext(context.active())?.traceId;
    const done = (o: Outcome<T>, detail: Record<string, unknown>) => {
      if (o.kind === "error" || o.kind === "invalid")
        log({
          msg: "api call failed",
          request_id: requestId,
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
        signal: AbortSignal.timeout(opts.timeoutMs ?? timeoutMs()),
        // Of the browser's headers, only the session cookie (011 R1) and, for
        // sign-up, sign-in and exposures, the visitor's address (021 R7, 016
        // R6). The calls that need the visitor's ID set it themselves (016 R7).
        headers: {
          ...traceHeaders,
          ...(opts.session
            ? { Cookie: `roomlock_session=${opts.session}` }
            : {}),
          ...(opts.clientAddress ? { "X-Real-Ip": opts.clientAddress } : {}),
        },
      });
      opts.onResponse?.(response);
      const status = response.status;
      if (status === 204)
        return done({ kind: "ok", status, data: undefined as T }, { status });
      if (isOk(status) && data !== undefined)
        return done({ kind: "ok", status, data: data as T }, { status });
      if (status === 404) return done({ kind: "not_found" }, { status });
      if (status === 401) return done({ kind: "unauthorized" }, { status });
      if (status === 403) return done({ kind: "forbidden" }, { status });
      if (status === 429) return done({ kind: "rate_limited" }, { status });
      if (status === 402 && isErrorBody(error))
        return done(
          { kind: "declined", message: error.details?.message ?? "" },
          { status }
        );
      if (status === 409 && isErrorBody(error))
        return done(
          {
            kind: "conflict",
            code: error.error,
            ...(error.details?.message
              ? { message: error.details.message }
              : {}),
          },
          { status }
        );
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

  // Accounts (spec 011 R2 to R6). The API decides what a valid email or
  // password is; these send what the form had, unchanged.
  type Credentials = { email: string; password: string };
  type UserResponse =
    paths["/auth/me"]["get"]["responses"]["200"]["content"]["application/json"];

  function signUp(body: Credentials, opts: CallOptions = {}) {
    return call<UserResponse>(
      "signUp",
      (c, init) => c.POST("/auth/signup", { ...init, body }),
      opts
    );
  }

  function logIn(body: Credentials, opts: CallOptions = {}) {
    return call<UserResponse>(
      "logIn",
      (c, init) => c.POST("/auth/login", { ...init, body }),
      opts
    );
  }

  function logOut(opts: CallOptions = {}) {
    return call<undefined>(
      "logOut",
      (c, init) => c.POST("/auth/logout", init),
      opts
    );
  }

  function getMe(opts: CallOptions = {}) {
    return call<UserResponse>(
      "getMe",
      (c, init) => c.GET("/auth/me", init),
      opts
    );
  }

  // Holds and bookings (spec 011 R8 to R16). Ids are strings that passed
  // parseId(); keys come from the server-rendered form (R8, R11).
  type Json<
    P extends keyof paths,
    M extends "get" | "post",
    S extends number,
  > = paths[P][M] extends {
    responses: Record<S, { content: { "application/json": infer B } }>;
  }
    ? B
    : never;
  type HoldResponse = Json<"/holds/{id}", "get", 200>;
  type BookingResponse = Json<"/bookings/{id}", "get", 200>;
  type BookingListResponse = Json<"/bookings", "get", 200>;
  const pathId = (id: string) => ({ id: id as unknown as number });

  function createHold(
    body: {
      roomTypeId: number;
      checkIn: string;
      checkOut: string;
      guests: number;
    },
    key: string,
    opts: CallOptions
  ) {
    return call<HoldResponse>(
      "createHold",
      (c, init) =>
        c.POST("/holds", {
          ...init,
          params: { header: { "Idempotency-Key": key } },
          body,
        }),
      opts
    );
  }

  function getHold(id: string, opts: CallOptions) {
    return call<HoldResponse>(
      "getHold",
      (c, init) =>
        c.GET("/holds/{id}", { ...init, params: { path: pathId(id) } }),
      opts
    );
  }

  function releaseHold(id: string, opts: CallOptions) {
    return call<HoldResponse>(
      "releaseHold",
      (c, init) =>
        c.POST("/holds/{id}/release", {
          ...init,
          params: { path: pathId(id) },
        }),
      opts
    );
  }

  function createBooking(
    body: { holdId: number; paymentMethod: string },
    key: string,
    opts: CallOptions,
    visitor?: string
  ) {
    return call<BookingResponse>(
      "createBooking",
      (c, init) =>
        c.POST("/bookings", {
          ...init,
          // Without a visitor, no X-Visitor-Id is sent (016 R7).
          params: {
            header: { "Idempotency-Key": key, "X-Visitor-Id": visitor },
          },
          body,
        }),
      opts
    );
  }

  function listBookings(opts: CallOptions) {
    return call<BookingListResponse>(
      "listBookings",
      (c, init) => c.GET("/bookings", init),
      opts
    );
  }

  function cancelBooking(id: string, opts: CallOptions) {
    return call<BookingResponse>(
      "cancelBooking",
      (c, init) =>
        c.POST("/bookings/{id}/cancel", {
          ...init,
          params: { path: pathId(id) },
        }),
      opts
    );
  }

  function getBooking(id: string, opts: CallOptions) {
    return call<BookingResponse>(
      "getBooking",
      (c, init) =>
        c.GET("/bookings/{id}", { ...init, params: { path: pathId(id) } }),
      opts
    );
  }

  // Experiments (spec 016 R2, R5). Keys match PRICE_KEY.
  function listAssignments(visitor: string, opts: CallOptions = {}) {
    return call<Json<"/experiments/assignments", "get", 200>>(
      "listAssignments",
      (c, init) =>
        c.GET("/experiments/assignments", {
          ...init,
          params: { header: { "X-Visitor-Id": visitor } },
        }),
      opts
    );
  }

  function recordExposure(key: string, visitor: string, opts: CallOptions) {
    return call<undefined>(
      "recordExposure",
      (c, init) =>
        c.POST("/experiments/{key}/exposures", {
          ...init,
          params: { header: { "X-Visitor-Id": visitor }, path: { key } },
        }),
      opts
    );
  }

  function unlinkVisitor(visitor: string, opts: CallOptions = {}) {
    return call<undefined>(
      "unlinkVisitor",
      (c, init) =>
        c.DELETE("/experiments/visitor", {
          ...init,
          params: { header: { "X-Visitor-Id": visitor } },
        }),
      opts
    );
  }

  // The admin's experiments (spec 016 R10 to R13). The API checks the role.
  type ExperimentBody = {
    key: string;
    description: string;
    treatmentPercent: number;
    baselineBps: number;
    minimumEffectBps: number;
  };

  function listExperiments(opts: CallOptions) {
    return call<Json<"/admin/experiments", "get", 200>>(
      "listExperiments",
      (c, init) => c.GET("/admin/experiments", init),
      opts
    );
  }

  function planExperiment(body: ExperimentBody, opts: CallOptions) {
    return call<Json<"/admin/experiments/plan", "post", 200>>(
      "planExperiment",
      (c, init) => c.POST("/admin/experiments/plan", { ...init, body }),
      opts
    );
  }

  function createExperiment(body: ExperimentBody, opts: CallOptions) {
    return call<Json<"/admin/experiments", "post", 201>>(
      "createExperiment",
      (c, init) => c.POST("/admin/experiments", { ...init, body }),
      opts
    );
  }

  function stopExperiment(key: string, opts: CallOptions) {
    return call<Json<"/admin/experiments/{key}/stop", "post", 200>>(
      "stopExperiment",
      (c, init) =>
        c.POST("/admin/experiments/{key}/stop", {
          ...init,
          params: { path: { key } },
        }),
      opts
    );
  }

  function getExperimentResults(key: string, opts: CallOptions) {
    return call<Json<"/admin/experiments/{key}/results", "get", 200>>(
      "getExperimentResults",
      (c, init) =>
        c.GET("/admin/experiments/{key}/results", {
          ...init,
          params: { path: { key } },
        }),
      opts
    );
  }

  return {
    searchHotels,
    getHotel,
    signUp,
    logIn,
    logOut,
    getMe,
    createHold,
    getHold,
    releaseHold,
    createBooking,
    listBookings,
    getBooking,
    cancelBooking,
    listAssignments,
    recordExposure,
    unlinkVisitor,
    listExperiments,
    planExperiment,
    createExperiment,
    stopExperiment,
    getExperimentResults,
  };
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
