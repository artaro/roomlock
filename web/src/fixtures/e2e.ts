import type { SearchResponse } from "./types";

// Pages 2 and 3 of the Bangkok search, for the fake API's Load more (spec 006).
// Validated against the contract with 005's fixtures (005 R10's test).
export const searchPage2: SearchResponse = {
  data: [
    {
      id: 5,
      name: "Lumpini Park View",
      city: "Bangkok",
      stars: 4,
      rating: 7.0,
      fromPrice: "4410.00",
      photo: null,
      freeCancellation: false,
      breakfastIncluded: false,
    },
    {
      id: 6,
      name: "Ari Corner Rooms",
      city: "Bangkok",
      stars: 3,
      rating: 6.8,
      fromPrice: "2150.00",
      photo: null,
      freeCancellation: false,
      breakfastIncluded: false,
    },
    {
      id: 7,
      name: "Thonglor House",
      city: "Bangkok",
      stars: 4,
      rating: 6.5,
      fromPrice: "5200.00",
      photo: null,
      freeCancellation: false,
      breakfastIncluded: false,
    },
    {
      id: 8,
      name: "Old Town Sleep Inn",
      city: "Bangkok",
      stars: 2,
      rating: 6.1,
      fromPrice: "1320.00",
      photo: null,
      freeCancellation: false,
      breakfastIncluded: false,
    },
  ],
  meta: { count: 4, nights: 2, nextCursor: "p3" },
};

export const searchPage3: SearchResponse = {
  data: [
    {
      id: 9,
      name: "Chinatown Lanterns",
      city: "Bangkok",
      stars: 3,
      rating: 5.9,
      fromPrice: "1980.00",
      photo: null,
      freeCancellation: false,
      breakfastIncluded: false,
    },
    {
      id: 10,
      name: "Bang Rak Studios",
      city: "Bangkok",
      stars: 2,
      rating: null,
      fromPrice: "1450.00",
      photo: null,
      freeCancellation: false,
      breakfastIncluded: false,
    },
  ],
  meta: { count: 2, nights: 2, nextCursor: null },
};
