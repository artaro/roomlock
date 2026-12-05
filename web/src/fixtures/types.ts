export type HotelSummary = { id: number; name: string; city: string; stars: number; rating: number | null; fromPrice: string };
export type Availability = { available: boolean; roomsLeft: number; totalPrice: string | null } | null;
export type RoomType = { id: number; name: string; capacity: number; basePrice: string; availability: Availability };
export type HotelDetail = { id: number; name: string; city: string; stars: number; rating: number | null; description: string; lat: number | null; lng: number | null; roomTypes: RoomType[] };
