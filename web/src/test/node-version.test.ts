import { readFileSync } from "node:fs";
import { join } from "node:path";

import { expect, test } from "vitest";

// CI tests on .nvmrc's Node, so the image has to run the same one. When they
// differed (Node 25 in the image), a wrong password on staging showed "Something
// went wrong": that Node's fetch fails on a 401 to a POST sent through Next.js.
test("the Docker image runs the Node version that CI tests", () => {
  const read = (file: string) =>
    readFileSync(join(process.cwd(), file), "utf8");
  const images = [...read("Dockerfile").matchAll(/^FROM node:(\S+)/gm)];
  expect(images.length).toBeGreaterThan(0);
  for (const [, tag] of images)
    expect(tag).toBe(`${read(".nvmrc").trim()}-alpine`);
});
