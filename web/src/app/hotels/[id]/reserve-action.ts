"use server";
import { redirect } from "next/navigation";

import { bookingsApi } from "@/lib/api/bookings";
import { readSession } from "@/lib/api/session";
import { readReserveFields, stayHref } from "@/lib/booking-fields";
import { RESERVE, type ReserveState } from "@/lib/booking-messages";
import { loginHref } from "@/lib/safe-next";

/**
 * Reserve (spec 011 R8): puts a 10-minute hold on one room and opens its
 * checkout. A public POST endpoint, so every field is checked first (R17).
 */
export async function reserveAction(
  prev: ReserveState,
  form: FormData
): Promise<ReserveState> {
  const n = (Number.isInteger(prev?.n) ? prev.n : 0) + 1;
  const f = readReserveFields(form);
  if (!f) return { n, error: RESERVE.generic };
  const hotelPage = stayHref(f.hotelId, f);
  const session = await readSession();
  if (!session) redirect(loginHref(hotelPage));

  const out = await bookingsApi.createHold(
    {
      roomTypeId: Number(f.roomTypeId),
      checkIn: f.checkIn,
      checkOut: f.checkOut,
      guests: Number(f.guests),
    },
    f.key,
    { session }
  );
  switch (out.kind) {
    case "ok":
      redirect(`/checkout/${out.data.data.id}`);
    // falls through: redirect() throws
    case "unauthorized":
      redirect(loginHref(hotelPage));
    // falls through: redirect() throws
    case "conflict":
      if (out.code === "no_availability") redirect(`${hotelPage}&notice=taken`);
      if (out.code === "too_many_holds")
        return { n, error: RESERVE.tooManyHolds };
      break;
    case "invalid":
      if (out.field === "guests") return { n, error: RESERVE.guests };
      if (out.field === "checkIn") return { n, error: RESERVE.checkIn };
      break;
  }
  return { n, error: RESERVE.generic };
}
