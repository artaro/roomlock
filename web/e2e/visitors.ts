// Visitors of spec 016's tests. The fake API gives each kind its own answer
// (mock-api.ts), and each test makes its own ID, so no test sees another's.
export const VISITOR_KINDS = [
  "control",
  "treatment",
  "other", // an experiment about something else
  "lookalike", // keys that are almost the price experiment's
  "two", // two price experiments: the first in the API's order counts
  "broken", // assignments answer 500
  "hanging", // assignments never answer
  // In the treatment, and recording the exposure goes wrong:
  "limited", // 429
  "gone", // 404
  "stopped", // 409
  "unrecorded", // 500
  "slow", // no answer
] as const;
export type VisitorKind = (typeof VISITOR_KINDS)[number];

/** A new visitor ID of this kind. A random one is of no kind but once in 350 million. */
export const visitorId = (kind: VisitorKind) =>
  (VISITOR_KINDS.indexOf(kind) + 1).toString(16).padStart(8, "0") +
  crypto.randomUUID().slice(8);
