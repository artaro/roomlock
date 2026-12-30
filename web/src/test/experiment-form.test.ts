import { describe, expect, test } from "vitest";

import {
  checkExperiment,
  type Errors,
  FIELD_ERRORS,
  INITIAL_EXPERIMENT,
  LIMITS,
  SUM_ERROR,
  type Values,
} from "@/lib/experiment-form";
import { EXPERIMENT_KEY, nextPriceKey, PRICE_KEY } from "@/lib/experiments";

import { loadOpenApi } from "./openapi";

const check = (more: Partial<Values>) =>
  checkExperiment({
    ...INITIAL_EXPERIMENT.values,
    description: "A test",
    ...more,
  });
const errors = (more: Partial<Values>): Errors => check(more).errors ?? {};

describe("016 R12", () => {
  test("016 R12: limits match the contract", () => {
    const { schemas } = loadOpenApi().components;
    const p = schemas.CreateExperimentRequest.properties;
    expect(LIMITS).toEqual({
      description: {
        min: p.description.minLength,
        max: p.description.maxLength,
      },
      treatmentPercent: {
        min: p.treatmentPercent.minimum,
        max: p.treatmentPercent.maximum,
      },
      baselineBps: { min: p.baselineBps.minimum, max: p.baselineBps.maximum },
      minimumEffectBps: {
        min: p.minimumEffectBps.minimum,
        max: p.minimumEffectBps.maximum,
      },
      sumBps: Number(
        /At most (\d+) together/.exec(p.minimumEffectBps.description)![1]
      ),
    });
    expect(EXPERIMENT_KEY.source).toBe(
      schemas.Experiment.properties.key.pattern
    );
  });

  test("016 R12: rates become whole basis points", () => {
    expect(check({}).input).toEqual({
      description: "A test",
      treatmentPercent: 50,
      baselineBps: 1000,
      minimumEffectBps: 200,
    });
    // 0.29 * 100 and 1.15 * 100 aren't whole in floating point.
    for (const [raw, bps] of [
      ["0.1", 10],
      ["0.29", 29],
      ["1.15", 115],
      [" 2.5 ", 250],
      ["02.05", 205],
      ["90", 9000],
    ] as const)
      expect(check({ baselineBps: raw }).input?.baselineBps, raw).toBe(bps);
    expect(check({ description: "  A test " }).input?.description).toBe(
      "A test"
    );
  });

  test("016 R12: each field's limits and texts", () => {
    const { description, treatmentPercent, baselineBps, minimumEffectBps } =
      FIELD_ERRORS;
    // The API counts characters, so an emoji is one.
    for (const ok of ["x", "x".repeat(200), "🏨".repeat(200)])
      expect(errors({ description: ok }), ok).toEqual({});
    for (const bad of [
      "",
      "  ",
      "x".repeat(201),
      "a\nb",
      "a\u0007b",
      "a\u0085b",
    ])
      expect(errors({ description: bad }), bad).toEqual({ description });
    for (const ok of ["10", "90", " 33 "])
      expect(errors({ treatmentPercent: ok }), ok).toEqual({});
    for (const bad of ["", "9", "91", "050", "10.5", "+50", "5e1", "๕๐", "50%"])
      expect(errors({ treatmentPercent: bad }), bad).toEqual({
        treatmentPercent,
      });
    for (const bad of [
      "",
      "0",
      "0.09",
      "90.01",
      "100",
      "2.555",
      "2.",
      ".5",
      "2,5",
      "-1",
      "1e1",
    ])
      expect(errors({ baselineBps: bad }), bad).toEqual({ baselineBps });
    for (const bad of ["", "0.09", "50.01", "2.555", "-2"])
      expect(errors({ minimumEffectBps: bad }), bad).toEqual({
        minimumEffectBps,
      });
  });

  test("016 R12: the rate and the rise together", () => {
    const sum = { minimumEffectBps: SUM_ERROR };
    expect(errors({ baselineBps: "49", minimumEffectBps: "50" })).toEqual({});
    expect(errors({ baselineBps: "49.01", minimumEffectBps: "50" })).toEqual(
      sum
    );
    expect(errors({ baselineBps: "90", minimumEffectBps: "9.01" })).toEqual(
      sum
    );
    // When one of them is wrong itself, only its own text shows.
    expect(errors({ baselineBps: "99", minimumEffectBps: "50" })).toEqual({
      baselineBps: FIELD_ERRORS.baselineBps,
    });
  });
});

describe("016 R13", () => {
  test("016 R13: the next key is the first unused one", () => {
    expect(nextPriceKey([])).toBe("price-display");
    expect(nextPriceKey(["other", "price-display-2"])).toBe("price-display");
    expect(nextPriceKey(["price-display"])).toBe("price-display-2");
    const nine = Array.from({ length: 9 }, (_, i) =>
      i === 0 ? "price-display" : `price-display-${i + 1}`
    );
    expect(nextPriceKey(nine)).toBe("price-display-10");
    expect(nextPriceKey(nine.filter((k) => k !== "price-display-4"))).toBe(
      "price-display-4"
    );
    for (const k of [...nine, "price-display-10", "price-display-20"])
      expect(PRICE_KEY.test(k) && EXPERIMENT_KEY.test(k), k).toBe(true);
    for (const k of [
      "price-display-1",
      "price-display-0",
      "price-display-02",
      "price-display-",
      "price-displays",
      "sim-price-display",
      "price-display\n",
    ])
      expect(PRICE_KEY.test(k), k).toBe(false);
  });
});
