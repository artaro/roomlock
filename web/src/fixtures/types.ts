// Hand-written API types for the mockups. Spec 006 replaces them with types
// generated from api/openapi.yaml; until then, 005 R10's test validates the
// fixture data against the contract, so these can't drift unnoticed.
export type HotelSummary = { id: number; name: string; city: string; stars: number; rating: number | null; fromPrice: string };
export type SearchResponse = { data: HotelSummary[]; meta: { count: number; nights: number; nextCursor: string | null } };

export type Availability = { available: boolean; roomsLeft: number; totalPrice: string | null };
export type RoomType = { id: number; name: string; capacity: number; basePrice: string; availability: Availability | null };
export type HotelDetail = {
  id: number; name: string; city: string; stars: number; rating: number | null;
  description: string; lat: number | null; lng: number | null; roomTypes: RoomType[];
};
export type DetailResponse = { data: HotelDetail; meta: { nights: number | null } };

export type ApiError = { error: "invalid_request" | "not_found" | "internal_error" };
