import { describe, expect, test, vi } from "vitest";

import type { ExperimentResult } from "@/fixtures/types";
import type { Outcome } from "@/lib/api/client";
import { stopExperiment } from "@/lib/api/experiments";
import {
  differenceLabel,
  isBorderline,
  pointsLabel,
  pValueLabel,
  rateLabel,
} from "@/lib/experiment-result";

vi.mock("server-only", () => ({}));

describe("016 R16", () => {
  test("016 R16: borderline", () => {
    const cases: [ExperimentResult["verdict"], number, number, boolean][] = [
      ["treatment_better", 0.001, 0.02, false],
      ["treatment_better", -0.0002, 0.0284, true],
      ["treatment_better", 0, 0.02, true], // 0 is inside at the edge
      ["treatment_better", 0.0000001, 0.02, false], // reads 0.00, isn't 0
      ["treatment_worse", -0.02, -0.001, false],
      ["treatment_worse", -0.02, 0.0001, true],
      ["treatment_worse", -0.02, 0, true],
      ["no_clear_difference", -0.01, 0.01, false],
      ["no_clear_difference", 0, 0.01, false],
      ["no_clear_difference", -0.01, 0, false],
      ["no_clear_difference", 0.0000001, 0.01, true],
      ["no_clear_difference", -0.01, -0.0000001, true],
    ];
    for (const [verdict, low, high, want] of cases)
      expect(
        isBorderline(verdict, { low, high }),
        `${verdict} ${low} to ${high}`
      ).toBe(want);
    for (const verdict of ["no_clear_difference", "treatment_better"] as const)
      expect(isBorderline(verdict, { low: null, high: null })).toBe(false);
  });

  test("016 R16: numbers", () => {
    expect(rateLabel(0.0682114033)).toBe("6.82%");
    expect(rateLabel(0)).toBe("0.00%");
    expect(rateLabel(1)).toBe("100.00%");
    expect(pointsLabel(0.0236917469)).toBe("+2.37");
    expect(pointsLabel(-0.0236917469)).toBe("−2.37");
    // What rounds to 0 has no sign.
    for (const d of [0, -0, 0.00001, -0.00001])
      expect(pointsLabel(d)).toBe("0.00");
    expect(pValueLabel(0.0001303426)).toBe("0.0001");
    expect(pValueLabel(0.0001)).toBe("0.0001");
    expect(pValueLabel(0.0000999)).toBe("under 0.0001");
    expect(pValueLabel(0)).toBe("under 0.0001");
    expect(pValueLabel(1)).toBe("1.0000");
    const variant = { visitors: 3841, booked: 0, rate: 0 };
    const t = { control: variant, treatment: variant, pValue: 1 };
    expect(
      differenceLabel({
        ...t,
        difference: 0.0236917469,
        low: 0.0115660251,
        high: 0.0358174688,
      })
    ).toBe("+2.37 points, 95% interval +1.16 to +3.58");
    expect(
      differenceLabel({ ...t, difference: 0, low: null, high: null })
    ).toBe("0.00 points");
  });
});

test("016 R14: only a stop without an answer is tried again, once", async () => {
  const answers = async (...kinds: ("ok" | "error" | "forbidden")[]) => {
    const stop = vi.fn();
    for (const kind of kinds) stop.mockResolvedValueOnce({ kind });
    const out: Outcome<unknown> = await stopExperiment("price-display", "s", {
      stopExperiment: stop,
    });
    return [out.kind, stop.mock.calls.length];
  };
  expect(await answers("ok")).toEqual(["ok", 1]);
  expect(await answers("forbidden")).toEqual(["forbidden", 1]);
  expect(await answers("error", "ok")).toEqual(["ok", 2]);
  expect(await answers("error", "error")).toEqual(["error", 2]);
});
