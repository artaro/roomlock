import { readFileSync } from "node:fs";
import { join } from "node:path";

import { describe, expect, test, vi } from "vitest";

import { hotelAvailable } from "@/fixtures/hotel";
import { searchResults } from "@/fixtures/search";
import { makeApi } from "@/lib/api/client";

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
const html = (status: number) =>
  new Response("<html>Bad gateway</html>", {
    status,
    headers: { "Content-Type": "text/html" },
  });

/** An API bound to a fake fetch that answers `respond` and records request URLs. */
function fake(
  respond: (url: URL) => Response | Promise<Response>,
  env: Record<string, string | undefined> = { API_URL: "http://api.test" }
) {
  const urls: URL[] = [];
  const log = vi.fn();
  const fetchImpl = (async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input));
    urls.push(url);
    return respond(url);
  }) as typeof fetch;
  return { api: makeApi(env, fetchImpl, log), urls, log };
}

const SEARCH = {
  city: "Bangkok",
  checkIn: "2027-01-15",
  checkOut: "2027-01-17",
  guests: "2",
};

describe("the API client", () => {
  test("006 R1: fixture types come from the generated schema", () => {
    // Every type in fixtures/types.ts is an alias of the generated schema: no
    // object literal type ({ … }) describes an API body by hand.
    const src = readFileSync(
      join(process.cwd(), "src/fixtures/types.ts"),
      "utf8"
    );
    const types = [...src.matchAll(/^export type (\w+) = (.+);$/gm)];
    expect(types.map((m) => m[1]).sort()).toEqual([
      "ApiError",
      "Availability",
      "Booking",
      "DetailResponse",
      "Experiment",
      "ExperimentResult",
      "Hold",
      "HotelDetail",
      "HotelSummary",
      "Photo",
      "RoomType",
      "SearchResponse",
    ]);
    for (const [, name, rhs] of types)
      expect(rhs, name).toMatch(
        /^(components|Json<operations|NonNullable<RoomType)/
      );
    expect(src).toMatch(/from "@\/lib\/api\/schema"/);
  });

  test("006 R2: API_URL default and production without it", async () => {
    const dev = fake(() => json(200, searchResults), {
      NODE_ENV: "development",
    });
    expect((await dev.api.searchHotels(SEARCH)).kind).toBe("ok");
    expect(dev.urls[0].origin).toBe("http://localhost:8080");

    const prod = fake(() => json(200, searchResults), {
      NODE_ENV: "production",
    });
    expect(await prod.api.searchHotels(SEARCH)).toEqual({ kind: "error" });
    expect(prod.urls).toHaveLength(0);
    expect(prod.log).toHaveBeenCalledWith(
      expect.objectContaining({
        operation: "searchHotels",
        error: "API_URL is not set",
      })
    );

    const set = fake(() => json(200, searchResults), {
      NODE_ENV: "production",
      API_URL: "http://api:8080",
    });
    await set.api.searchHotels(SEARCH);
    expect(set.urls[0].origin).toBe("http://api:8080");
  });

  test("006 R3: maps responses to outcomes", async () => {
    const outcome = async (
      respond: () => Response | Promise<Response>,
      env?: Record<string, string>
    ) => fake(respond, env).api.searchHotels(SEARCH);
    expect(await outcome(() => json(200, searchResults))).toEqual({
      kind: "ok",
      status: 200,
      data: searchResults,
    });
    expect(
      await outcome(() =>
        json(400, {
          error: "invalid_request",
          details: { field: "checkIn", message: "must not be in the past" },
        })
      )
    ).toEqual({
      kind: "invalid",
      field: "checkIn",
      message: "must not be in the past",
    });
    expect(
      await outcome(() => json(400, { error: "invalid_request" }))
    ).toEqual({ kind: "invalid", field: "", message: "" });
    expect(await outcome(() => html(400))).toEqual({ kind: "error" }); // a proxy's page, not our Error body
    expect(await outcome(() => json(404, { error: "not_found" }))).toEqual({
      kind: "not_found",
    });
    expect(await outcome(() => json(500, { error: "internal_error" }))).toEqual(
      { kind: "error" }
    );
    expect(await outcome(() => html(502))).toEqual({ kind: "error" });
    expect(
      await outcome(() => new Response("not json", { status: 200 }))
    ).toEqual({ kind: "error" });
    expect(
      await outcome(() => Promise.reject(new TypeError("fetch failed")))
    ).toEqual({ kind: "error" });
    // The timeout: a fetch that only ends when its signal aborts.
    const slowFetch = (async (input: RequestInfo | URL, init?: RequestInit) =>
      new Promise<Response>((_, reject) => {
        const signal = input instanceof Request ? input.signal : init?.signal;
        signal?.addEventListener("abort", () => reject(signal.reason));
      })) as typeof fetch;
    const log = vi.fn();
    const timed = makeApi(
      { API_URL: "http://api.test", API_TIMEOUT_MS: "50" },
      slowFetch,
      log
    );
    expect(await timed.searchHotels(SEARCH)).toEqual({ kind: "error" });
    expect(log).toHaveBeenCalledWith(
      expect.objectContaining({ error: "TimeoutError" })
    );
    // getHotel maps the same way.
    const h = fake((u) =>
      u.pathname === "/hotels/1"
        ? json(200, hotelAvailable)
        : json(404, { error: "not_found" })
    );
    expect((await h.api.getHotel("1", {})).kind).toBe("ok");
    expect(await h.api.getHotel("2", {})).toEqual({ kind: "not_found" });
  });

  test("006 R3: logs status and duration, never the body", async () => {
    const secret = "internal-detail-xyz";
    const { api, log } = fake(() =>
      json(500, { error: "internal_error", leak: secret })
    );
    await api.getHotel("1", { checkIn: "2027-01-15", checkOut: "2027-01-17" });
    expect(log).toHaveBeenCalledTimes(1);
    const line = log.mock.calls[0][0];
    expect(line).toMatchObject({ operation: "getHotel", status: 500 });
    expect(typeof line.duration_ms).toBe("number");
    expect(JSON.stringify(line)).not.toContain(secret);
    // Success isn't logged.
    const ok = fake(() => json(200, searchResults));
    await ok.api.searchHotels(SEARCH);
    expect(ok.log).not.toHaveBeenCalled();
  });

  test("006 R4: forwards the URL's values to the API", async () => {
    const { api, urls } = fake(() => json(200, searchResults));
    await api.searchHotels({
      ...SEARCH,
      guests: "abc",
      minPrice: "1500.50",
      stars: ["4", "5"],
      sort: "price_asc",
      cursor: "c1",
    });
    const u = urls[0];
    expect(u.pathname).toBe("/hotels");
    expect(u.search).toContain("stars=4,5"); // one value, bare comma (form, explode: false)
    expect(Object.fromEntries(u.searchParams)).toEqual({
      city: "Bangkok",
      checkIn: "2027-01-15",
      checkOut: "2027-01-17",
      guests: "abc",
      minPrice: "1500.50",
      stars: "4,5",
      sort: "price_asc",
      cursor: "c1",
    });
    // Absent values are left out, never sent empty.
    await api.searchHotels(SEARCH);
    expect([...urls[1].searchParams.keys()]).toEqual([
      "city",
      "checkIn",
      "checkOut",
      "guests",
    ]);
    await api.getHotel("007", {});
    expect(urls[2].pathname).toBe("/hotels/007");
    expect(urls[2].search).toBe("");
  });
});

describe("the visitor's ID", () => {
  const VISITOR = "7f3c1e52-9a4b-4d6e-8c21-5b0f9e7a1d34";

  test("016 R8: log lines leave the visitor out", async () => {
    const answers: [string, () => Response | Promise<Response>][] = [
      ["500", () => json(500, { error: "internal_error" })],
      ["400", () => json(400, { error: "invalid_request", details: {} })],
      ["html", () => html(200)],
      // An error that names what it was sending.
      ["network", () => Promise.reject(new TypeError(`fetch ${VISITOR}`))],
    ];
    for (const [name, respond] of answers) {
      const { api, urls, log } = fake(respond);
      await api.listAssignments(VISITOR);
      await api.recordExposure("price-display", VISITOR, {});
      const body = { holdId: 1, paymentMethod: "pm_card_ok" };
      await api.createBooking(body, "k", { session: "s" }, VISITOR);
      expect(log, name).toHaveBeenCalledTimes(3);
      expect(JSON.stringify(log.mock.calls), name).not.toContain(VISITOR);
      expect(urls.join(), name).not.toContain(VISITOR);
    }
  });
});
