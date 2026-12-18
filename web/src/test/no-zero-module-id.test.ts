import { describe, expect, test } from "vitest";

import { type ChunkGraphLike, moveOffZero } from "@/lib/no-zero-module-id";

function graph(ids: Record<string, string | number | null>) {
  const g: ChunkGraphLike<string> = {
    getModuleId: (m) => ids[m],
    setModuleId: (m, id) => {
      ids[m] = id;
    },
  };
  return { g, ids };
}

describe("no module id 0 (Next 15.5 client manifest bug)", () => {
  test("moves the module with id 0 to the smallest unused id", () => {
    const { g, ids } = graph({ a: 0, b: 1, c: 2, d: 4, e: null });
    expect(moveOffZero(Object.keys(ids), g)).toBe("a");
    expect(ids).toEqual({ a: 3, b: 1, c: 2, d: 4, e: null });
  });

  test("skips ids used as strings too", () => {
    const { g, ids } = graph({ a: 0, b: "1" });
    moveOffZero(Object.keys(ids), g);
    expect(ids.a).toBe(2);
  });

  test("leaves the ids alone when none is 0", () => {
    const { g, ids } = graph({ a: 7, b: "0x", c: null });
    expect(moveOffZero(Object.keys(ids), g)).toBeUndefined();
    expect(ids).toEqual({ a: 7, b: "0x", c: null });
  });
});
