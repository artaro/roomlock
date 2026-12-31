import Ajv2020 from "ajv/dist/2020";
import addFormats from "ajv-formats";
import { describe, expect, test } from "vitest";

import * as e2e from "@/fixtures/e2e";
import * as experiments from "@/fixtures/experiments";
import * as hotel from "@/fixtures/hotel";
import * as search from "@/fixtures/search";
import type { DetailResponse, SearchResponse } from "@/fixtures/types";

import { loadOpenApi } from "./openapi";

// Validates the mockup fixtures against api/openapi.yaml (005 R10), by JSON
// pointers into the OpenAPI document. In a pointer "/" is "~1" and braces are
// percent-encoded.
const ajv = new Ajv2020({ strict: false, allErrors: true });
addFormats(ajv);
ajv.addSchema(loadOpenApi(), "openapi.yaml");

const ok200 = (path: string) =>
  `openapi.yaml#/paths/${path.replaceAll("/", "~1").replace("{", "%7B").replace("}", "%7D")}/get/responses/200/content/application~1json/schema`;
const SCHEMA = {
  search: ok200("/hotels"),
  detail: ok200("/hotels/{id}"),
  summary: "openapi.yaml#/components/schemas/HotelSummary",
  hotel: "openapi.yaml#/components/schemas/HotelDetail",
  error: "openapi.yaml#/components/schemas/Error",
};

const SEARCH_FIXTURES: Record<string, SearchResponse> = {
  searchResults: search.searchResults,
  searchLastPage: search.searchLastPage,
  searchEmpty: search.searchEmpty,
  // The fake API's extra pages (spec 006).
  searchPage2: e2e.searchPage2,
  searchPage3: e2e.searchPage3,
};
const EXPERIMENT_FIXTURES = {
  experimentsMixed: experiments.experimentsMixed,
  experimentsUsed: experiments.experimentsUsed,
};
const DETAIL_FIXTURES: Record<string, DetailResponse> = {
  hotelAvailable: hotel.hotelAvailable,
  hotelNoDates: hotel.hotelNoDates,
  hotelNoFit: hotel.hotelNoFit,
};
const ERROR_FIXTURES = {
  searchError: search.searchError,
  hotelNotFound: hotel.hotelNotFound,
  hotelError: hotel.hotelError,
};

/** Schema errors as "fixture: /path message", empty when valid. */
function problems(name: string, schema: string, data: unknown): string[] {
  const validate = ajv.getSchema(schema);
  if (!validate) throw new Error(`no schema at ${schema}`);
  return validate(data)
    ? []
    : (validate.errors ?? []).map(
        (e) => `${name}: ${e.instancePath || "/"} ${e.message}`
      );
}

/** The rules that tie fields together, which a schema can't see. */
function crossFieldProblems(
  name: string,
  r: SearchResponse | DetailResponse
): string[] {
  const out: string[] = [];
  if ("count" in r.meta) {
    const s = r as SearchResponse;
    if (s.meta.count !== s.data.length)
      out.push(
        `${name}: meta.count ${s.meta.count} != data.length ${s.data.length}`
      );
    return out;
  }
  const d = r as DetailResponse;
  d.data.roomTypes.forEach((rt, i) => {
    const a = rt.availability;
    if (a && !a.available && (a.roomsLeft !== 0 || a.totalPrice !== null))
      out.push(
        `${name}: /data/roomTypes/${i} unavailable but roomsLeft ${a.roomsLeft}, totalPrice ${a.totalPrice}`
      );
    if (a && a.available && a.totalPrice === null)
      out.push(`${name}: /data/roomTypes/${i} available with no totalPrice`);
  });
  const allNull = d.data.roomTypes.every((rt) => rt.availability === null);
  const anyNull = d.data.roomTypes.some((rt) => rt.availability === null);
  if (d.meta.nights === null && !allNull)
    out.push(`${name}: meta.nights is null but some availability is not`);
  if (d.meta.nights !== null && anyNull)
    out.push(`${name}: meta.nights is set but some availability is null`);
  return out;
}

describe("fixtures against the API contract", () => {
  test("005 R10: fixtures validate against the OpenAPI schemas", () => {
    const found = [
      ...Object.entries(SEARCH_FIXTURES).flatMap(([n, f]) => [
        ...problems(n, SCHEMA.search, f),
        ...f.data.flatMap((h, i) =>
          problems(`${n}.data[${i}]`, SCHEMA.summary, h)
        ),
      ]),
      ...Object.entries(DETAIL_FIXTURES).flatMap(([n, f]) => [
        ...problems(n, SCHEMA.detail, f),
        ...problems(`${n}.data`, SCHEMA.hotel, f.data),
      ]),
      ...Object.entries(ERROR_FIXTURES).flatMap(([n, f]) =>
        problems(n, SCHEMA.error, f)
      ),
    ];
    expect(found).toEqual([]);
    expect(hotel.hotelNotFound.error).toBe("not_found");
    expect(hotel.hotelError.error).toBe("internal_error");
    expect(search.searchError.error).toBe("internal_error");

    // The validator isn't vacuous: a bad fixture fails, naming the path.
    const bad = {
      ...hotel.hotelAvailable,
      data: {
        ...hotel.hotelAvailable.data,
        rating: 11,
        roomTypes: [
          { ...hotel.hotelAvailable.data.roomTypes[0], basePrice: "3168" },
        ],
      },
    };
    expect(problems("bad", SCHEMA.detail, bad).join("\n")).toMatch(
      /bad: \/data\/rating [^]*\/data\/roomTypes\/0\/basePrice/
    );
    expect(problems("bad", SCHEMA.error, { error: "nope" })).not.toEqual([]);
  });

  test("016 R11: experiment fixtures validate against the OpenAPI schemas", () => {
    const list = ok200("/admin/experiments");
    const plan = ok200("/admin/experiments/plan").replace("/get/", "/post/");
    expect([
      ...Object.entries(EXPERIMENT_FIXTURES).flatMap(([n, data]) =>
        problems(n, list, { data })
      ),
      ...problems("planFixture", plan, experiments.planFixture),
    ]).toEqual([]);
    expect(problems("bad", list, { data: [{ key: "x" }] })).not.toEqual([]);
  });

  test("016 R15: result fixtures validate against the OpenAPI schemas", () => {
    const results = ok200("/admin/experiments/{key}/results");
    const all = Object.entries(experiments.experimentResults);
    expect(all.flatMap(([n, data]) => problems(n, results, { data }))).toEqual(
      []
    );
    expect(
      problems("bad", results, { data: { ...all[0][1], verdict: "won" } })
    ).not.toEqual([]);
    // Numbers come with a verdict, and only then.
    for (const [n, r] of all)
      expect(r.test !== null, n).toBe(/^(treatment_|no_clear)/.test(r.verdict));
  });

  test("005 R10: fixtures obey the cross-field rules", () => {
    const all = { ...SEARCH_FIXTURES, ...DETAIL_FIXTURES };
    expect(
      Object.entries(all).flatMap(([n, f]) => crossFieldProblems(n, f))
    ).toEqual([]);
    // The last page has no cursor; the default page has one.
    expect(search.searchLastPage.meta.nextCursor).toBeNull();
    expect(search.searchEmpty.meta.nextCursor).toBeNull();
    expect(search.searchResults.meta.nextCursor).not.toBeNull();
    // no-dates: every availability null and nights null.
    expect(hotel.hotelNoDates.meta.nights).toBeNull();

    // The checks catch what they claim to.
    const [, , sold] = hotel.hotelAvailable.data.roomTypes;
    const broken: DetailResponse = {
      data: {
        ...hotel.hotelAvailable.data,
        roomTypes: [
          {
            ...sold,
            availability: {
              available: false,
              roomsLeft: 2,
              totalPrice: "1.00",
            },
          },
          { ...sold, availability: null },
        ],
      },
      meta: { nights: 2 },
    };
    expect(crossFieldProblems("broken", broken)).toHaveLength(2);
    expect(
      crossFieldProblems("count", {
        ...search.searchResults,
        meta: { ...search.searchResults.meta, count: 9 },
      })
    ).toHaveLength(1);
  });
});
