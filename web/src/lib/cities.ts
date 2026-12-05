// The home page's popular cities (spec 006 R22). They must exist in the seed
// (api/cmd/seed); the stack job's test 006 R27 fails if one has no hotels.
export const POPULAR_CITIES = [
  "Bangkok",
  "Chiang Mai",
  "Phuket",
  "Singapore",
  "Tokyo",
  "Seoul",
] as const;
