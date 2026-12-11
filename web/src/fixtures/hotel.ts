import type { ApiError, DetailResponse, HotelDetail } from "./types";

// GET /hotels/1?checkIn=2027-01-15&checkOut=2027-01-17&guests=2
const riverside: HotelDetail = {
  id: 1,
  name: "Riverside Teak House",
  city: "Bangkok",
  stars: 4,
  rating: 8.6,
  description:
    "A restored 1920s teak house on the Chao Phraya, five minutes by boat from the Grand Palace. Breakfast is served on the river terrace, and every room has a rain shower.",
  lat: 13.7389,
  lng: 100.4931,
  photo: null,
  // The API's order (004 R9): available first, then total price, then base price.
  roomTypes: [
    {
      id: 11,
      name: "Garden Double",
      capacity: 2,
      basePrice: "3168.00",
      photo: null,
      freeCancellation: false,
      breakfastIncluded: false,
      availability: { available: true, roomsLeft: 6, totalPrice: "6336.00" },
    },
    {
      id: 12,
      name: "River View Deluxe",
      capacity: 2,
      basePrice: "4590.00",
      photo: null,
      freeCancellation: false,
      breakfastIncluded: false,
      availability: { available: true, roomsLeft: 2, totalPrice: "9180.00" },
    },
    {
      id: 13,
      name: "Family Suite",
      capacity: 4,
      basePrice: "7250.50",
      photo: null,
      freeCancellation: false,
      breakfastIncluded: false,
      availability: { available: false, roomsLeft: 0, totalPrice: null },
    },
  ],
};

export const hotelAvailable: DetailResponse = {
  data: riverside,
  meta: { nights: 2 },
};

// GET /hotels/1?guests=2 (no dates: 004 R5, ordered by base price)
export const hotelNoDates: DetailResponse = {
  data: {
    ...riverside,
    roomTypes: riverside.roomTypes.map((r) => ({ ...r, availability: null })),
  },
  meta: { nights: null },
};

// GET /hotels/2?checkIn=…&checkOut=…&guests=6: no room type sleeps 6 (004 R8).
// Also the unrated hotel with no description and no coordinates (R9).
export const hotelNoFit: DetailResponse = {
  data: {
    id: 2,
    name: "The Sukhumvit Loft",
    city: "Bangkok",
    stars: 3,
    rating: null,
    description: "",
    lat: null,
    lng: null,
    photo: null,
    roomTypes: [],
  },
  meta: { nights: 2 },
};
export const NO_FIT_GUESTS = 6;

export const hotelNotFound: ApiError = { error: "not_found" };
export const hotelError: ApiError = { error: "internal_error" };
