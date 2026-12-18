import { fromISODate } from "./dates";
import { one } from "./form-fields";
import { isId } from "./ids";

// The fields of the reserve, pay and release forms (spec 011 R17). Each
// reader returns undefined when any field fails, so the action calls nothing.

export const IDEMPOTENCY_KEY = /^[A-Za-z0-9._:-]{1,128}$/;
const GUESTS = /^([1-9]|10)$/;
const isDate = (v: string) =>
  /^\d{4}-\d{2}-\d{2}$/.test(v) && fromISODate(v) !== undefined;

/** The five test cards of R11, in the order the form lists them. */
export const PAYMENT_METHODS = [
  { token: "pm_card_ok", label: "Payment succeeds" },
  { token: "pm_card_declined", label: "Card declined" },
  { token: "pm_card_insufficient_funds", label: "Not enough money" },
  { token: "pm_card_timeout", label: "Bank answers too late" },
  { token: "pm_provider_down", label: "Payment service down" },
] as const;
const TOKENS: readonly string[] = PAYMENT_METHODS.map((m) => m.token);

export type Stay = { checkIn: string; checkOut: string; guests: string };

function readStayFields(form: FormData): Stay | undefined {
  const checkIn = one(form, "checkIn", isDate);
  const checkOut = one(form, "checkOut", isDate);
  const guests = one(form, "guests", GUESTS);
  if (!checkIn || !checkOut || !guests) return undefined;
  return { checkIn, checkOut, guests };
}

export function readReserveFields(form: FormData) {
  const hotelId = one(form, "hotelId", isId);
  const roomTypeId = one(form, "roomTypeId", isId);
  const key = one(form, "idempotencyKey", IDEMPOTENCY_KEY);
  const stay = readStayFields(form);
  if (!hotelId || !roomTypeId || !key || !stay) return undefined;
  return { hotelId, roomTypeId, key, ...stay };
}

export function readPayFields(form: FormData) {
  const holdId = one(form, "holdId", isId);
  const paymentMethod = one(form, "paymentMethod", (v) => TOKENS.includes(v));
  const key = one(form, "idempotencyKey", IDEMPOTENCY_KEY);
  if (!holdId || !paymentMethod || !key) return undefined;
  return { holdId, paymentMethod, key };
}

export function readReleaseFields(form: FormData) {
  const holdId = one(form, "holdId", isId);
  const hotelId = one(form, "hotelId", isId);
  const stay = readStayFields(form);
  if (!holdId || !hotelId || !stay) return undefined;
  return { holdId, hotelId, ...stay };
}

/** The hotel page for a stay, the target of "Choose dates again" (R9, R13, R14). */
export const stayHref = (hotelId: string | number, s: Stay) =>
  `/hotels/${hotelId}?${new URLSearchParams({ checkIn: s.checkIn, checkOut: s.checkOut, guests: s.guests })}`;
