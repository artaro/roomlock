import { readFileSync } from "node:fs";
import { join } from "node:path";

import { parse } from "yaml";

// api/openapi.yaml, read by the tests that check the web against the contract (005 R6, R10).
// Vitest runs from web/, so the repo root is one level up.
export const OPENAPI_PATH = join(process.cwd(), "..", "api", "openapi.yaml");
export const loadOpenApi = () => parse(readFileSync(OPENAPI_PATH, "utf8"));
