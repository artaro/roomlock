import { NIGHTS_MAX, NIGHTS_MIN } from "./limits";

// Calendar dates for the picker (spec 005 R5). react-day-picker works with
// local-midnight Date objects, so these helpers do too, and count nights in
// calendar days so a daylight-saving change can't shift the count.

/** YYYY-MM-DD for `now` in `timeZone`. */
function isoDay(now: Date, timeZone: string): string {
  return new Intl.DateTimeFormat("en-CA", {
    timeZone,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).format(now);
}

function fromIso(iso: string): Date {
  const [y, m, d] = iso.split("-").map(Number);
  return new Date(y, m - 1, d);
}

/**
 * The first day a stay may start: the later of today in the browser's time
 * zone and today in UTC, because the API checks check-in against UTC today
 * (R5a). Example: Los Angeles at 20:00 on 1 Jan is already 2 Jan in UTC.
 */
export function earliestCheckIn(now: Date, timeZone: string): Date {
  const local = isoDay(now, timeZone);
  const utc = isoDay(now, "UTC");
  return fromIso(local > utc ? local : utc); // ISO dates compare as strings
}

/** The browser's own earliest check-in. */
export function earliestCheckInHere(): Date {
  return earliestCheckIn(
    new Date(),
    Intl.DateTimeFormat().resolvedOptions().timeZone
  );
}

export function addDays(d: Date, n: number): Date {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate() + n);
}

/** Whole calendar days from `a` to `b`. */
export function nightsBetween(a: Date, b: Date): number {
  return Math.round(
    (Date.UTC(b.getFullYear(), b.getMonth(), b.getDate()) -
      Date.UTC(a.getFullYear(), a.getMonth(), a.getDate())) /
      86_400_000
  );
}

/** A stay the API accepts: starts on or after `earliest`, 1 to 30 nights (R5b). */
export function isAllowedStay(
  checkIn: Date,
  checkOut: Date,
  earliest: Date
): boolean {
  const n = nightsBetween(checkIn, checkOut);
  return (
    nightsBetween(earliest, checkIn) >= 0 && n >= NIGHTS_MIN && n <= NIGHTS_MAX
  );
}

const short = (d: Date) =>
  d.toLocaleDateString("en-GB", {
    weekday: "short",
    day: "numeric",
    month: "short",
  });

export const plural = (n: number, one: string, many: string) =>
  `${n} ${n === 1 ? one : many}`;

/** The picker's trigger text (R5d). */
export function rangeLabel(from?: Date, to?: Date): string {
  if (!from) return "Add dates";
  if (!to) return `${short(from)} – Add check-out`;
  return `${short(from)} – ${short(to)} · ${plural(nightsBetween(from, to), "night", "nights")}`;
}

/** A day button's accessible name: starts with the visible number (R5f). */
export function dayLabel(d: Date, selected: boolean): string {
  const month = d.toLocaleDateString("en-GB", {
    month: "long",
    year: "numeric",
  });
  const weekday = d.toLocaleDateString("en-GB", { weekday: "long" });
  return `${d.getDate()} ${month}, ${weekday}${selected ? ", selected" : ""}`;
}

export type Range = { from?: Date; to?: Date };

/**
 * The range after clicking `day` (R5b, R5c). With no check-in, or a full
 * range, the click starts a new range; a day before the check-in also starts
 * a new range; otherwise it is the check-out.
 */
export function pickDay(range: Range | undefined, day: Date): Range {
  if (!range?.from || range.to || nightsBetween(range.from, day) < 0)
    return { from: day, to: undefined };
  return { from: range.from, to: day };
}

/**
 * Whether a day is disabled in the picker (R5a, R5b). Before the earliest
 * check-in nothing can be picked. Once a check-in is chosen, the check-out
 * must be 1 to 30 nights later; earlier days stay enabled because clicking
 * one starts a new range (R5c).
 */
export function isDayDisabled(
  day: Date,
  range: Range | undefined,
  earliest: Date
): boolean {
  if (nightsBetween(earliest, day) < 0) return true;
  if (range?.from && !range.to) {
    const n = nightsBetween(range.from, day);
    return n === 0 || n > NIGHTS_MAX;
  }
  return false;
}

// Dates between the URL and the picker (spec 006 R6). Server components pass
// dates to client components only as YYYY-MM-DD strings: React would send a
// Date as a UTC instant, which shows as the day before west of UTC.

const ISO_DAY = /^(\d{4})-(\d{2})-(\d{2})$/;

/** YYYY-MM-DD from the local calendar day (never toISOString, which is UTC). */
export function toISODate(d: Date): string {
  const p = (n: number, w = 2) => String(n).padStart(w, "0");
  return `${p(d.getFullYear(), 4)}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

/** Local midnight of a YYYY-MM-DD day; undefined if malformed or impossible (2027-02-30). */
export function fromISODate(s: string | undefined): Date | undefined {
  const m = s ? ISO_DAY.exec(s) : null;
  if (!m) return undefined;
  const [y, mo, d] = [Number(m[1]), Number(m[2]), Number(m[3])];
  const date = new Date(y, mo - 1, d);
  // new Date rolls 30 Feb over to 2 Mar: a real day reads back the same.
  return date.getFullYear() === y &&
    date.getMonth() === mo - 1 &&
    date.getDate() === d
    ? date
    : undefined;
}

/** YYYY-MM-DD for today + n days in UTC (the API's calendar, 002 R10). */
export function utcDayPlus(now: Date, n: number): string {
  return new Date(
    Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate() + n)
  )
    .toISOString()
    .slice(0, 10);
}

const MONTHS = [
  "Jan",
  "Feb",
  "Mar",
  "Apr",
  "May",
  "Jun",
  "Jul",
  "Aug",
  "Sep",
  "Oct",
  "Nov",
  "Dec",
];

/**
 * "24 Dec – 27 Dec 2026" from two `YYYY-MM-DD` strings (spec 011 R16),
 * read from the string's parts, never through a Date in the browser's zone
 * (P8). The year shows once when both days share it.
 */
export function stayLabel(checkIn: string, checkOut: string): string {
  const parts = (s: string) => {
    const [y, m, d] = s.split("-").map(Number);
    return { y, label: `${d} ${MONTHS[m - 1]}` };
  };
  const a = parts(checkIn);
  const b = parts(checkOut);
  return a.y === b.y
    ? `${a.label} – ${b.label} ${b.y}`
    : `${a.label} ${a.y} – ${b.label} ${b.y}`;
}

/** "23 Dec 2026" from a `YYYY-MM-DD` string, read from its parts (P8). */
export function dayLabelOf(iso: string): string {
  const [y, m, d] = iso.split("-").map(Number);
  return `${d} ${MONTHS[m - 1]} ${y}`;
}

/** The `YYYY-MM-DD` day before one, in UTC. */
export function dayBefore(iso: string): string {
  const [y, m, d] = iso.split("-").map(Number);
  return new Date(Date.UTC(y, m - 1, d - 1)).toISOString().slice(0, 10);
}
