import type { ApiError, Photo, SearchResponse } from "./types";

// GET /hotels?city=Bangkok&checkIn=2027-01-15&checkOut=2027-01-17&guests=2
const hotels: SearchResponse["data"] = [
  {
    id: 1,
    name: "Riverside Teak House",
    city: "Bangkok",
    stars: 4,
    rating: 8.6,
    fromPrice: "6336.00",
    photo: {
      url: "/photos/hotel-07-1280.webp",
      smallUrl: "/photos/hotel-07-640.webp",
    },
    freeCancellation: true,
    breakfastIncluded: true,
  },
  {
    id: 2,
    name: "The Sukhumvit Loft",
    city: "Bangkok",
    stars: 3,
    rating: null,
    fromPrice: "2980.50",
    photo: null,
    freeCancellation: false,
    breakfastIncluded: true,
  },
  // 80 characters: wraps to two lines, then truncates (edge case in 005 section 5).
  {
    id: 3,
    name: "The Chao Phraya Grand Residences & Spa by the Old Customs House Pier in Bang Rak",
    city: "Bangkok",
    stars: 5,
    rating: 9.2,
    fromPrice: "14820.00",
    photo: {
      url: "/photos/hotel-12-1280.webp",
      smallUrl: "/photos/hotel-12-640.webp",
    },
    freeCancellation: true,
    breakfastIncluded: false,
  },
  {
    id: 4,
    name: "Silom Garden Inn",
    city: "Bangkok",
    stars: 2,
    rating: 7.1,
    fromPrice: "1890.00",
    photo: {
      url: "/photos/hotel-21-1280.webp",
      smallUrl: "/photos/hotel-21-640.webp",
    },
    freeCancellation: false,
    breakfastIncluded: false,
  },
];

export const searchResults: SearchResponse = {
  data: hotels,
  meta: { count: 4, nights: 2, nextCursor: "eyJ2IjoxLCJrIjoiLTg2IiwiaWQiOjR9" },
};
export const searchLastPage: SearchResponse = {
  data: hotels,
  meta: { count: 4, nights: 2, nextCursor: null },
};
export const searchEmpty: SearchResponse = {
  data: [],
  meta: { count: 0, nights: 2, nextCursor: null },
};
export const searchError: ApiError = { error: "internal_error" };

export const SEARCH = {
  city: "Bangkok",
  checkIn: new Date(2027, 0, 15),
  checkOut: new Date(2027, 0, 17),
  guests: 2,
};
/** The same search as the form's values: dates as YYYY-MM-DD strings (006 R6). */
export const SEARCH_VALUES = {
  city: "Bangkok",
  checkIn: "2027-01-15",
  checkOut: "2027-01-17",
  guests: 2,
};

// The mockups' "today": their fixed stay must stay pickable after its dates pass,
// so the pickers that show SEARCH's dates use this instead of the real clock.
export const MOCKUP_EARLIEST = new Date(2027, 0, 5);

// A photo whose files don't exist: the /design page's failed-load state (020 R13).
export const BROKEN_PHOTO: Photo = {
  url: "/photos/missing-1280.webp",
  smallUrl: "/photos/missing-640.webp",
};
