import type { HotelDetail } from "./types";
export const hotelAvailable: HotelDetail = {
  id: 1, name: "Riverside Teak House", city: "Bangkok", stars: 4, rating: 8.6,
  description: "A restored 1920s teak house on the Chao Phraya, five minutes by boat from the Grand Palace. Breakfast is served on the river terrace, and every room has a rain shower.",
  lat: 13.7389, lng: 100.4931,
  roomTypes: [
    { id: 11, name: "Garden Double", capacity: 2, basePrice: "3168.00", availability: { available: true, roomsLeft: 6, totalPrice: "6336.00" } },
    { id: 12, name: "River View Deluxe", capacity: 2, basePrice: "4590.00", availability: { available: true, roomsLeft: 2, totalPrice: "9180.00" } },
    { id: 13, name: "Family Suite", capacity: 4, basePrice: "7250.50", availability: { available: false, roomsLeft: 0, totalPrice: null } },
  ],
};
export const hotelNoDates: HotelDetail = { ...hotelAvailable, roomTypes: hotelAvailable.roomTypes.map((r) => ({ ...r, availability: null })) };
