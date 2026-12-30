// API types for fixtures and components, all generated from api/openapi.yaml
// (`npm run gen:api`, spec 006 R1). Only aliases live here: no API body is
// described by hand, so a contract change is a compile error, not drift.
import type { components, operations } from "@/lib/api/schema";

type Json<R> = R extends { content: { "application/json": infer B } }
  ? B
  : never;

export type HotelSummary = components["schemas"]["HotelSummary"];
export type HotelDetail = components["schemas"]["HotelDetail"];
export type RoomType = components["schemas"]["RoomType"];
export type Photo = components["schemas"]["Photo"];
export type Availability = NonNullable<RoomType["availability"]>;
export type ApiError = components["schemas"]["Error"];
export type SearchResponse = Json<operations["searchHotels"]["responses"][200]>;
export type DetailResponse = Json<operations["getHotel"]["responses"][200]>;
export type Hold = components["schemas"]["Hold"];
export type Booking = components["schemas"]["Booking"];
export type Experiment = components["schemas"]["Experiment"];
export type ExperimentResult = components["schemas"]["ExperimentResult"];
