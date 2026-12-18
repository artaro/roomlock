import { EXPIRED } from "./booking-messages";

// The hold's countdown (spec 011 R10). The server sends how long is left by
// its own clock; the browser only measures time passed since the page
// loaded, so a wrong clock on the visitor's computer changes nothing.

/** "9:59": whole seconds rounded up, so 0:00 shows only at the end. */
export function clockLabel(ms: number): string {
  const s = Math.max(0, Math.ceil(ms / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

/** What to announce when the time left moves from `before` to `now`: only the three moments R10 names. */
export function announcementFor(
  before: number,
  now: number
): string | undefined {
  if (before > 0 && now <= 0) return EXPIRED.title;
  if (before > 60_000 && now <= 60_000) return "1 minute left to pay";
  if (before > 300_000 && now <= 300_000) return "5 minutes left to pay";
  return undefined;
}

/** Time left after `elapsedMs` since the page loaded, never below 0. */
export const timeLeft = (remainingMs: number, elapsedMs: number) =>
  Math.max(0, remainingMs - elapsedMs);
