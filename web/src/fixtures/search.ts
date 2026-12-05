import type { HotelSummary } from "./types";
export const searchResults: { data: HotelSummary[]; meta: { count: number; nights: number | null; nextCursor: string | null } } = {
  data: [
    { id: 1, name: "Riverside Teak House", city: "Bangkok", stars: 4, rating: 8.6, fromPrice: "6336.00" },
    { id: 2, name: "The Sukhumvit Loft", city: "Bangkok", stars: 3, rating: null, fromPrice: "2980.50" },
    { id: 3, name: "Chao Phraya Grand Residences & Spa by the Old Customs House Pier, Bang Rak", city: "Bangkok", stars: 5, rating: 9.2, fromPrice: "14820.00" },
    { id: 4, name: "Silom Garden Inn", city: "Bangkok", stars: 2, rating: 7.1, fromPrice: "1890.00" },
  ],
  meta: { count: 4, nights: 2, nextCursor: "eyJpZCI6NH0" },
};
