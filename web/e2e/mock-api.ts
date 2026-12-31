// The fake API for spec 006's e2e tests (section 6, "The fake API"). It
// serves only fixtures that 005 R10's test validates against the contract,
// and picks its answer from the request, so every page state can be reached
// by a URL. Run by Playwright: node e2e/mock-api.ts (Node strips the types).
import { randomBytes } from "node:crypto";
import {
  createServer,
  type IncomingMessage,
  type ServerResponse,
} from "node:http";

import { searchPage2, searchPage3 } from "../src/fixtures/e2e.ts";
import {
  experimentResults,
  experimentsMixed,
  experimentsUsed,
  makeExperiment,
  planFixture,
} from "../src/fixtures/experiments.ts";
import {
  hotelAvailable,
  hotelNoDates,
  hotelNoFit,
} from "../src/fixtures/hotel.ts";
import {
  searchEmpty,
  searchLastPage,
  searchResults,
} from "../src/fixtures/search.ts";
import { VISITOR_KINDS } from "./visitors.ts";

const PORT = Number(process.env.MOCK_API_PORT ?? 3124);
type Call = {
  path: string;
  query: Record<string, string>;
  search: string;
  method: string;
  cookie: string;
  /** The email of a sign-up or sign-in, so a test finds its own call. */
  email?: string;
  /** POST /holds and /bookings: the Idempotency-Key; bookings also the payment method (011 R8, R11, R12). */
  key?: string;
  paymentMethod?: string;
  /** X-Visitor-Id and X-Real-Ip, on any call (016 R6, R7). */
  visitor?: string;
  address?: string;
  /** POST /admin/experiments and /plan: what was sent (016 R12, R13). */
  body?: unknown;
};
const calls: Call[] = [];
const flakyFailed = new Set<string>(); // Flaky cities whose first Load more already failed
const onceFailed = new Set<string>(); // Onceerror cities and stuck visitors whose first request already failed

const send = (
  res: ServerResponse,
  status: number,
  body: unknown,
  delayMs = 0
) =>
  setTimeout(() => {
    res.writeHead(status, { "Content-Type": "application/json" });
    res.end(JSON.stringify(body));
  }, delayMs);
const invalid = (field: string, message: string) => ({
  error: "invalid_request",
  details: { field, message },
});
const todayUTC = () => new Date().toISOString().slice(0, 10);
const page1 = {
  ...searchResults,
  meta: { ...searchResults.meta, nextCursor: "p2" },
};

function search(res: ServerResponse, q: Record<string, string>) {
  // The first word picks the behaviour; more words tag a test's own requests.
  const kind = (q.city ?? "").trim().split(/\s+/)[0].toLowerCase();
  const PAGES: Record<string, unknown> = { p2: searchPage2, p3: searchPage3 };
  const pages = (): unknown => PAGES[q.cursor ?? ""] ?? page1;
  switch (kind) {
    case "bangkok":
      return send(res, 200, pages());
    case "lastpage":
      return send(res, 200, searchLastPage);
    case "nowhere":
      return send(res, 200, searchEmpty);
    case "badtown":
      return send(res, 400, invalid("checkIn", "must not be in the past"));
    case "badfilter":
      return send(
        res,
        400,
        invalid("minPrice", "must be a non-negative amount")
      );
    case "errorville":
      return send(res, 500, { error: "internal_error" });
    case "slowtown":
      return send(res, 200, pages(), 1500);
    case "hangtown":
      return send(res, 200, pages(), 6000);
    case "onceerror": {
      // The first request for each tagged city fails; later ones succeed (Try again, 006 R11).
      const city = q.city.trim();
      if (!onceFailed.has(city)) {
        onceFailed.add(city);
        return send(res, 500, { error: "internal_error" });
      }
      return send(res, 200, pages(), 800);
    }
    case "flaky": {
      const city = q.city.trim();
      if (q.cursor === "p2" && !flakyFailed.has(city)) {
        flakyFailed.add(city);
        return send(res, 500, { error: "internal_error" });
      }
      return send(res, 200, pages());
    }
    default:
      return send(res, 200, searchEmpty);
  }
}

const nightsOf = (q: Record<string, string>) =>
  (Date.parse(q.checkOut) - Date.parse(q.checkIn)) / 86_400_000;

function hotel(res: ServerResponse, id: string, q: Record<string, string>) {
  if (id === "404") return send(res, 404, { error: "not_found" });
  if (id === "500") return send(res, 500, { error: "internal_error" });
  if (id === "9223372036854775808")
    return send(res, 400, invalid("id", "must be a positive whole number"));
  const n = Number(id);
  const slow = id === "800";
  if (!slow && !(Number.isInteger(n) && n >= 1 && n <= 99))
    return send(res, 404, { error: "not_found" });
  if (q.checkIn !== undefined && q.checkIn < todayUTC())
    return send(res, 400, invalid("checkIn", "must not be in the past"));
  const guests = Number(q.guests ?? "1");
  let base = hotelNoDates;
  if (guests >= 5) base = hotelNoFit;
  else if (q.checkIn && q.checkOut) base = hotelAvailable;
  const roomTypes = base.data.roomTypes.map((r) =>
    soldOut.has(`${r.id} ${q.checkIn}`)
      ? {
          ...r,
          availability: { available: false, roomsLeft: 0, totalPrice: null },
        }
      : r
  );
  // The path's id, so each test can use its own hotel and count its own calls.
  send(
    res,
    200,
    {
      data: { ...base.data, id: n, roomTypes },
      meta: {
        nights: base === hotelAvailable ? nightsOf(q) : base.meta.nights,
      },
    },
    slow ? 1500 : 0
  );
}

// ---- Spec 016: experiments. The first 8 digits of the visitor's ID pick the
// answer (e2e/helpers.ts, visitorId); any other visitor has no experiment.
const RUNNING: Record<string, [key: string, variant: string][]> = {
  control: [["price-display", "control"]],
  treatment: [["price-display", "treatment"]],
  other: [["photo-size", "treatment"]],
  lookalike: [
    ["a-price-display", "treatment"],
    ["price-display-02", "treatment"],
    ["price-display-1", "treatment"],
    ["price-display-x", "treatment"],
    ["price-displays", "treatment"],
  ],
  two: [
    ["photo-size", "treatment"],
    ["price-display-10", "control"],
    ["price-display-2", "treatment"],
  ],
};
async function visitorExperiments(
  req: IncomingMessage,
  res: ServerResponse,
  path: string
) {
  const visitor = String(req.headers["x-visitor-id"] ?? "");
  if (!visitor) return send(res, 400, invalid("X-Visitor-Id", "is required"));
  const kind = VISITOR_KINDS[Number.parseInt(visitor.slice(0, 8), 16) - 1];
  if (path === "/experiments/visitor") {
    if (kind === "stuck" && !onceFailed.has(visitor)) {
      onceFailed.add(visitor);
      return internal(res);
    }
    res.writeHead(204);
    return res.end();
  }
  if (path === "/experiments/assignments") {
    if (kind === "broken") return internal(res);
    if (kind === "hanging") return; // never answers
    const running = RUNNING[kind] ?? (kind ? RUNNING.treatment : []);
    return send(res, 200, {
      data: running.map(([experimentKey, variant]) => ({
        experimentKey,
        variant,
      })),
    });
  }
  switch (kind) {
    case "limited":
      return send(res, 429, { error: "too_many_requests" });
    case "gone":
      return send(res, 404, { error: "not_found" });
    case "stopped":
      return conflict(res, "experiment_stopped");
    case "unrecorded":
      return internal(res);
    case "slow":
      return; // never answers
  }
  res.writeHead(204);
  res.end();
}

// ---- Spec 011: accounts. The email's first word (before "-" or "@") picks
// the behaviour, the rest makes it unique to a test:
//   both:   limited → 429 (spec 021)
//   signup: taken → 409, error → 500, nocookie → 201 without Set-Cookie
//   login:  error → 500; any password but PASSWORD → 401
//   me:     meerror → 500;   logout: stuck → 500
const PASSWORD = "correct horse battery";
const sessions = new Map<string, string>(); // token → email
const kindOf = (email: string) => email.split(/[-@]/)[0].toLowerCase();
const isAdmin = (email: string) => kindOf(email).startsWith("admin");
const SESSION_ATTRS = "Path=/; HttpOnly; SameSite=Lax";

function readJSON(req: IncomingMessage): Promise<Record<string, unknown>> {
  return new Promise((resolve) => {
    let body = "";
    req.on("data", (c) => (body += c));
    req.on("end", () => {
      try {
        resolve(JSON.parse(body || "{}"));
      } catch {
        resolve({});
      }
    });
  });
}

function sessionOf(req: IncomingMessage): string | undefined {
  const m = /(?:^|;\s*)roomlock_session=([^;]*)/.exec(req.headers.cookie ?? "");
  return m ? sessions.get(m[1]) : undefined;
}

const user = (email: string) => ({
  data: {
    id: 7,
    email,
    role: isAdmin(email) ? "admin" : "guest",
    createdAt: "2026-12-01T09:00:00Z",
  },
});

function signIn(
  res: ServerResponse,
  status: number,
  email: string,
  cookie = true
) {
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
  };
  if (cookie) {
    const token = randomBytes(32).toString("base64url"); // 43 characters
    sessions.set(token, email);
    headers["Set-Cookie"] =
      `roomlock_session=${token}; ${SESSION_ATTRS}; Max-Age=604800`;
  }
  res.writeHead(status, headers);
  res.end(JSON.stringify(user(email)));
}

async function auth(
  req: IncomingMessage,
  res: ServerResponse,
  path: string,
  call: Call
) {
  if (path === "/auth/me") {
    const email = sessionOf(req);
    if (email === undefined) return send(res, 401, { error: "unauthorized" });
    if (kindOf(email) === "meerror")
      return send(res, 500, { error: "internal_error" });
    return send(res, 200, user(email));
  }
  if (path === "/auth/logout") {
    const email = sessionOf(req);
    if (email !== undefined && kindOf(email) === "stuck")
      return send(res, 500, { error: "internal_error" });
    const token = /roomlock_session=([^;]*)/.exec(req.headers.cookie ?? "");
    if (token) sessions.delete(token[1]);
    res.writeHead(204, {
      "Set-Cookie": `roomlock_session=; ${SESSION_ATTRS}; Max-Age=0`,
    });
    return res.end();
  }
  const body = await readJSON(req);
  const email = typeof body.email === "string" ? body.email : "";
  call.email = email;
  const password = typeof body.password === "string" ? body.password : "";
  if (!email.includes("@"))
    return send(res, 400, invalid("email", "must be a valid email address"));
  const kind = kindOf(email);
  if (kind === "error") return send(res, 500, { error: "internal_error" });
  if (kind === "limited") {
    res.setHeader("Retry-After", "60");
    return send(res, 429, { error: "too_many_requests" });
  }
  if (path === "/auth/login") {
    if (password !== PASSWORD)
      return send(res, 401, { error: "invalid_credentials" });
    return signIn(res, 200, email);
  }
  if ([...password].length < 12)
    return send(
      res,
      400,
      invalid("password", "must be at least 12 characters")
    );
  if (kind === "taken")
    return send(res, 409, {
      error: "conflict",
      details: {
        field: "email",
        message: "an account with this email already exists",
      },
    });
  return signIn(res, 201, email, kind !== "nocookie");
}

// ---- Spec 011: holds and bookings, kept per signed-in email. The email's
// first word picks the behaviour, as for accounts:
//   POST /holds:    taken → 409 no_availability, full → 409 too_many_holds,
//                   toomany → 400 guests, past → 400 checkIn, holderror → 500,
//                   lapsed → an expired hold, freed → a released hold,
//                   stale → active but expiresAt already passed
//   POST /bookings: busy → 409 too_many_bookings, flaky → the first answer
//                   per key is lost (500 after the booking is made),
//                   lost → always 500, slowpay → answers after 6 s
//   GET /bookings:  listerror → 500;  release: releaseerror → 500
// The payment method decides the rest, as the fake provider does (010 6.4):
// pm_card_timeout is pending for 5 s then confirmed, pm_provider_down pending
// for 8 s then failed, and pm_forever_pending (mock only) stays pending.
// Fixed bookings 501 to 510 exist for every guest (cancels stick per guest),
// for the trip page states; GET /bookings: fifty → 50 bookings.
type MockHold = {
  id: number;
  owner: string;
  hotelId: number;
  roomTypeId: number;
  checkIn: string;
  checkOut: string;
  nights: number;
  guests: number;
  totalPrice: string;
  status: "active" | "expired" | "booked" | "released";
  createdAt: string;
  expiresAt: string;
};
type MockBooking = {
  id: number;
  owner: string;
  holdId: number;
  paymentMethod: string;
  createdMs: number;
  hold: MockHold;
  status: "pending" | "confirmed" | "failed" | "cancelled";
  failureReason: string | null;
  refund: { amount: string; status: "pending" | "succeeded" } | null;
};
const holds = new Map<number, MockHold>();
const soldOut = new Set<string>(); // "roomTypeId checkIn" taken by a "taken" user
const bookings = new Map<number, MockBooking>();
const holdKeys = new Map<string, { id: number; body: string }>();
const bookingKeys = new Map<string, { id: number; body: string }>();
const lostOnce = new Set<string>();
let nextHoldId = 100;
let nextBookingId = 1000;
const DECLINES: Record<string, [string, string]> = {
  pm_card_declined: ["card_declined", "The card was declined."],
  pm_card_insufficient_funds: [
    "insufficient_funds",
    "The card has insufficient funds.",
  ],
};
const PAYMENT_METHODS = [
  "pm_card_ok",
  "pm_card_declined",
  "pm_card_insufficient_funds",
  "pm_card_timeout",
  "pm_provider_down",
  "pm_forever_pending",
];
const iso = (ms: number) => new Date(ms).toISOString().replace(/\.\d+Z$/, "Z");
const daysFromToday = (n: number) =>
  new Date(Date.now() + n * 86_400_000).toISOString().slice(0, 10);
const internal = (res: ServerResponse) =>
  send(res, 500, { error: "internal_error" });
const conflict = (res: ServerResponse, error: string, status = 409) =>
  send(res, status, { error, details: { message: error } });

function holdJSON(h: MockHold) {
  const rest: Partial<MockHold> = { ...h };
  delete rest.owner;
  return rest;
}

/** The booking as GET answers it, moving slow payments on with time. */
function bookingJSON(b: MockBooking) {
  const age = Date.now() - b.createdMs;
  if (
    b.status === "pending" &&
    b.paymentMethod === "pm_card_timeout" &&
    age >= 5000
  )
    b.status = "confirmed";
  if (
    b.status === "pending" &&
    b.paymentMethod === "pm_provider_down" &&
    age >= 8000
  ) {
    b.status = "failed";
    b.failureReason = "provider_unavailable";
  }
  const h = b.hold;
  const room = hotelAvailable.data.roomTypes.find((r) => r.id === h.roomTypeId);
  return {
    id: b.id,
    holdId: b.holdId,
    hotelId: h.hotelId,
    hotelName: hotelAvailable.data.name,
    roomTypeId: h.roomTypeId,
    roomTypeName: room?.name ?? "Room",
    checkIn: h.checkIn,
    checkOut: h.checkOut,
    nights: h.nights,
    guests: h.guests,
    totalPrice: h.totalPrice,
    status: b.status,
    freeCancellation: room?.freeCancellation ?? false,
    failureReason: b.status === "failed" ? b.failureReason : null,
    createdAt: iso(b.createdMs),
    confirmedAt:
      b.status === "confirmed" || b.status === "cancelled"
        ? iso(b.createdMs)
        : null,
    cancelledAt: b.status === "cancelled" ? iso(b.createdMs + 60_000) : null,
    refund: b.refund,
  };
}

/** Fixed bookings per guest, so a cancel sticks for that guest only. */
const fixedByOwner = new Map<string, MockBooking>();
function fixedFor(id: number, owner: string): MockBooking | undefined {
  const k = `${owner} ${id}`;
  if (!fixedByOwner.has(k)) {
    const b = fixedBooking(id, owner);
    if (b) fixedByOwner.set(k, b);
  }
  return fixedByOwner.get(k);
}

function fixedBooking(id: number, owner: string): MockBooking | undefined {
  const base = (roomTypeId: number, totalPrice: string): MockHold => ({
    id: id - 400,
    owner,
    hotelId: 1,
    roomTypeId,
    checkIn: daysFromToday(30),
    checkOut: daysFromToday(32),
    nights: 2,
    guests: 2,
    totalPrice,
    status: "booked",
    createdAt: iso(Date.now() - 3_600_000),
    expiresAt: iso(Date.now() - 3_000_000),
  });
  const b = (
    status: MockBooking["status"],
    roomTypeId = 11,
    extra: Partial<MockBooking> = {},
    totalPrice = "6336.00"
  ): MockBooking => ({
    id,
    owner,
    holdId: id - 400,
    paymentMethod: "pm_card_ok",
    createdMs: Date.now() - 3_600_000,
    hold: base(roomTypeId, totalPrice),
    status,
    failureReason: null,
    refund: null,
    ...extra,
  });
  switch (id) {
    case 501:
      return b("confirmed");
    case 502:
      return b("pending", 11, { paymentMethod: "pm_forever_pending" });
    case 503:
      return b("failed", 11, { failureReason: "card_declined" });
    case 504:
      return b("failed", 11, { failureReason: "provider_unavailable" });
    case 505:
      return b("cancelled", 11, {
        refund: { amount: "6336.00", status: "pending" },
      });
    case 506:
      return b("cancelled", 11, {
        refund: { amount: "6336.00", status: "succeeded" },
      });
    case 507:
      return b("cancelled", 12, {}, "9180.00");
    case 508:
      return b("cancelled", 12, {}, "0.00");
    case 509: {
      // Check-in is today in UTC: too late to cancel (011 R15).
      const today = b("confirmed");
      today.hold.checkIn = daysFromToday(0);
      today.hold.checkOut = daysFromToday(2);
      return today;
    }
    case 510:
      return b("confirmed", 12, {}, "9180.00");
  }
  return undefined;
}

/** 50 confirmed bookings, newest first, as the API caps the list (010 R13). */
function fiftyBookings(owner: string) {
  return Array.from({ length: 50 }, (_, i) => {
    const b = fixedBooking(501, owner)!;
    b.id = 2000 - i;
    return bookingJSON(b);
  });
}

/** POST /bookings/{id}/cancel (010 R12), with the guest's kind picking failures:
 *  cancelerror → 500, closed → 409 cancellation_closed,
 *  notcancellable → 409 booking_not_cancellable, flakycancel → first 500. */
function cancelBooking(res: ServerResponse, b: MockBooking, kind: string) {
  if (kind === "cancelerror") return internal(res);
  if (kind === "closed") return conflict(res, "cancellation_closed");
  if (kind === "notcancellable")
    return conflict(res, "booking_not_cancellable");
  if (kind === "flakycancel" && !lostOnce.has(`cancel ${b.owner} ${b.id}`)) {
    lostOnce.add(`cancel ${b.owner} ${b.id}`);
    return internal(res);
  }
  const json = bookingJSON(b);
  if (b.status === "cancelled") return send(res, 200, { data: json });
  if (b.status !== "confirmed") return conflict(res, "booking_not_cancellable");
  if (b.hold.checkIn <= daysFromToday(0))
    return conflict(res, "cancellation_closed");
  b.status = "cancelled";
  b.refund = json.freeCancellation
    ? { amount: b.hold.totalPrice, status: "pending" }
    : null;
  send(res, 200, { data: bookingJSON(b) });
}

/** A path id the API would reject with 400, as 004 R3 does. */
const badId = (id: string) =>
  !/^[1-9]\d{0,18}$/.test(id) ||
  BigInt(id) > BigInt("9223372036854775807") ||
  id === "9223372036854775807";

async function createHold(
  req: IncomingMessage,
  res: ServerResponse,
  email: string,
  call: Call
) {
  const raw = await readJSON(req);
  call.key = String(req.headers["idempotency-key"] ?? "");
  const key = `${email} ${req.headers["idempotency-key"] ?? ""}`;
  const body = JSON.stringify(raw);
  const seen = holdKeys.get(key);
  if (seen) {
    if (seen.body !== body) return conflict(res, "idempotency_conflict");
    return send(res, 200, { data: holdJSON(holds.get(seen.id)!) });
  }
  const kind = kindOf(email);
  if (kind === "taken") {
    // The room is gone for that check-in day, so the refreshed page shows it sold out.
    soldOut.add(`${raw.roomTypeId} ${raw.checkIn}`);
    return conflict(res, "no_availability");
  }
  if (kind === "full") return conflict(res, "too_many_holds");
  if (kind === "toomany")
    return send(res, 400, invalid("guests", "exceeds the room's capacity"));
  if (kind === "past")
    return send(res, 400, invalid("checkIn", "must not be in the past"));
  if (kind === "holderror") return internal(res);
  const room = hotelAvailable.data.roomTypes.find(
    (r) => r.id === raw.roomTypeId
  );
  if (!room) return send(res, 404, { error: "not_found" });
  const now = Date.now();
  const STATUS: Record<string, MockHold["status"]> = {
    lapsed: "expired",
    freed: "released",
  };
  const h: MockHold = {
    id: nextHoldId++,
    owner: email,
    hotelId: 1,
    roomTypeId: room.id,
    checkIn: String(raw.checkIn),
    checkOut: String(raw.checkOut),
    nights: 2,
    guests: Number(raw.guests),
    totalPrice: room.availability?.totalPrice ?? "0.00",
    status: STATUS[kind] ?? "active",
    createdAt: iso(now),
    expiresAt: iso(kind === "stale" ? now - 1000 : now + 600_000),
  };
  holds.set(h.id, h);
  holdKeys.set(key, { id: h.id, body });
  send(res, 201, { data: holdJSON(h) });
}

/** POST /bookings: the answer for a booking's current state (010 R7). */
function bookingAnswer(
  res: ServerResponse,
  b: MockBooking,
  created: boolean,
  delayMs = 0
) {
  const json = bookingJSON(b);
  if (b.status === "failed") {
    const msg =
      DECLINES[b.paymentMethod]?.[1] ??
      "The payment could not be completed. No money was taken.";
    return send(
      res,
      402,
      {
        error: "payment_declined",
        details: { field: "paymentMethod", message: msg },
      },
      delayMs
    );
  }
  let status = created ? 201 : 200;
  if (b.status === "pending") status = 202;
  send(res, status, { data: json }, delayMs);
}

/** A new booking's status from its test card (010 section 6.4). */
function paidStatus(pm: string): MockBooking["status"] {
  if (DECLINES[pm]) return "failed";
  return pm === "pm_card_ok" ? "confirmed" : "pending";
}

async function createBooking(
  req: IncomingMessage,
  res: ServerResponse,
  email: string,
  call: Call
) {
  const raw = await readJSON(req);
  const k = String(req.headers["idempotency-key"] ?? "");
  call.key = k;
  call.paymentMethod = String(raw.paymentMethod);
  const kind = kindOf(email);
  const key = `${email} ${k}`;
  const body = JSON.stringify(raw);
  if (kind === "lost") return internal(res);
  const delay = kind === "slowpay" ? 6000 : 0;
  const seen = bookingKeys.get(key);
  if (seen) {
    if (seen.body !== body) return conflict(res, "idempotency_conflict");
    return bookingAnswer(res, bookings.get(seen.id)!, false, delay);
  }
  if (!PAYMENT_METHODS.includes(String(raw.paymentMethod)))
    return send(res, 400, invalid("paymentMethod", "is not a known test card"));
  const h = holds.get(Number(raw.holdId));
  if (!h || h.owner !== email) return send(res, 404, { error: "not_found" });
  if (h.status === "booked") return conflict(res, "hold_booked");
  if (h.status !== "active") return conflict(res, "hold_not_active");
  if (kind === "busy") return conflict(res, "too_many_bookings");
  const pm = String(raw.paymentMethod);
  const decline = DECLINES[pm];
  const b: MockBooking = {
    id: nextBookingId++,
    owner: email,
    holdId: h.id,
    paymentMethod: pm,
    createdMs: Date.now(),
    hold: h,
    status: paidStatus(pm),
    failureReason: decline ? decline[0] : null,
    refund: null,
  };
  bookings.set(b.id, b);
  bookingKeys.set(key, { id: b.id, body });
  // A declined card makes the hold active again (010 R8).
  if (!decline) h.status = "booked";
  if (kind === "flaky" && !lostOnce.has(key)) {
    lostOnce.add(key);
    return internal(res);
  }
  bookingAnswer(res, b, true, delay);
}

async function holdsAndBookings(
  req: IncomingMessage,
  res: ServerResponse,
  path: string,
  call: Call
) {
  const email = sessionOf(req);
  if (email === undefined) return send(res, 401, { error: "unauthorized" });
  call.email = email;
  const kind = kindOf(email);
  const method = req.method ?? "GET";
  if (path === "/holds" && method === "POST")
    return createHold(req, res, email, call);
  if (path === "/bookings" && method === "POST")
    return createBooking(req, res, email, call);
  if (path === "/bookings") {
    if (kind === "listerror") return internal(res);
    if (kind === "fifty") return send(res, 200, { data: fiftyBookings(email) });
    const mine = [...bookings.values()]
      .filter((b) => b.owner === email)
      .reverse();
    return send(res, 200, { data: mine.slice(0, 50).map(bookingJSON) });
  }
  const hm = /^\/holds\/([^/]+)(\/release)?$/.exec(path);
  if (hm) {
    if (badId(hm[1]))
      return send(res, 400, invalid("id", "must be a positive whole number"));
    if (hm[1] === "500") return internal(res);
    const h = holds.get(Number(hm[1]));
    if (!h || h.owner !== email) return send(res, 404, { error: "not_found" });
    if (!hm[2]) return send(res, 200, { data: holdJSON(h) });
    if (kind === "releaseerror") return internal(res);
    if (h.status === "booked") return conflict(res, "hold_booked");
    if (h.status !== "active") return conflict(res, "hold_not_active");
    h.status = "released";
    return send(res, 200, { data: holdJSON(h) });
  }
  const bm = /^\/bookings\/([^/]+)(\/cancel)?$/.exec(path);
  if (bm) {
    if (badId(bm[1]))
      return send(res, 400, invalid("id", "must be a positive whole number"));
    if (bm[1] === "500") return internal(res);
    const b = fixedFor(Number(bm[1]), email) ?? bookings.get(Number(bm[1]));
    if (!b || b.owner !== email) return send(res, 404, { error: "not_found" });
    if (!bm[2]) return send(res, 200, { data: bookingJSON(b) });
    return cancelBooking(res, b, kind);
  }
  send(res, 404, { error: "not_found" });
}

// ---- Spec 016: experiments, a list per admin. An email whose first word
// starts with "admin" is an admin, and that word picks the behaviour:
//   list:   adminmixed → running, stopped and simulated; adminused → two used
//           price keys and another running experiment; adminrunning → the price
//           experiment runs; adminlisterror → 500; adminonce → 500 the first
//           time; adminlater → 500 from the second time; any other → empty
//   plan:   adminplanerror → 500, adminrefused → 400 baselineBps,
//           adminbadkey → 400 key
//   create: admintaken → 409, admincreateerror → 500, adminhang → no answer
//   stop:   adminstoponce → no answer the first time; adminstopfail → the
//           connection is cut, every time
//   result: adminresults, adminstoponce and adminstopfail have one experiment
//           for each key of experimentResults; the others' have no visitors
const experimentsOf = new Map<string, ReturnType<typeof makeExperiment>[]>();
const stops = new Map<string, number>(); // how often each admin pressed Stop
const listed = new Map<string, number>(); // how often each admin asked for the list

function listExperiments(res: ServerResponse, email: string) {
  const kind = kindOf(email);
  const times = (listed.get(email) ?? 0) + 1;
  listed.set(email, times);
  if (
    kind === "adminlisterror" ||
    (kind === "adminonce" && times === 1) ||
    (kind === "adminlater" && times > 1)
  )
    return internal(res);
  send(res, 200, { data: experimentsOf.get(email) });
}

/** Stops like the API: for good, and a second time changes nothing (015 R9). */
function stopExperiment(res: ServerResponse, email: string, key: string) {
  const kind = kindOf(email);
  const times = (stops.get(email) ?? 0) + 1;
  stops.set(email, times);
  if (kind === "adminstopfail") return void res.destroy();
  if (kind === "adminstoponce" && times === 1) return; // never answers
  const mine = experimentsOf.get(email)!;
  const i = mine.findIndex((e) => e.key === key);
  if (i < 0) return send(res, 404, { error: "not_found" });
  mine[i] = {
    ...mine[i],
    stoppedAt: mine[i].stoppedAt ?? new Date().toISOString(),
  };
  send(res, 200, { data: mine[i] });
}

async function experiments(
  req: IncomingMessage,
  res: ServerResponse,
  path: string,
  call: Call
) {
  const email = sessionOf(req);
  if (email === undefined) return send(res, 401, { error: "unauthorized" });
  call.email = email;
  if (!isAdmin(email)) return send(res, 403, { error: "forbidden" });
  const kind = kindOf(email);
  if (!experimentsOf.has(email)) {
    const results = Object.values(experimentResults).map((r) => r.experiment);
    const START: Record<string, ReturnType<typeof makeExperiment>[]> = {
      adminmixed: experimentsMixed,
      adminused: experimentsUsed,
      adminrunning: [makeExperiment("price-display-2")],
      adminresults: results,
      adminstoponce: results,
      adminstopfail: results,
    };
    experimentsOf.set(email, [...(START[kind] ?? [])]);
  }
  const mine = experimentsOf.get(email)!;
  if (path === "/admin/experiments" && req.method === "GET")
    return listExperiments(res, email);
  const stop = /^\/admin\/experiments\/([^/]+)\/stop$/.exec(path);
  if (stop && req.method === "POST") return stopExperiment(res, email, stop[1]);
  if (req.method === "POST") {
    const body = await readJSON(req);
    call.body = body;
    if (path === "/admin/experiments/plan") {
      if (kind === "adminplanerror") return internal(res);
      if (kind === "adminrefused")
        return send(res, 400, invalid("baselineBps", "must be a whole number"));
      if (kind === "adminbadkey")
        return send(res, 400, invalid("key", "must be 3 to 50 characters"));
      return send(res, 200, planFixture);
    }
    if (path !== "/admin/experiments")
      return send(res, 404, { error: "not_found" });
    if (kind === "adminhang") return;
    if (kind === "admincreateerror") return internal(res);
    if (kind === "admintaken") return conflict(res, "conflict");
    const e = {
      ...makeExperiment(String(body.key)),
      description: String(body.description),
    };
    mine.unshift(e);
    return send(res, 201, { data: e });
  }
  const m = /^\/admin\/experiments\/([^/]+)\/results$/.exec(path);
  if (m && kind === "adminlisterror") return internal(res);
  const e = mine.find((x) => x.key === m?.[1]);
  if (!e) return send(res, 404, { error: "not_found" });
  const r = experimentResults[e.key] ?? experimentResults["no-visitors"];
  // Stopped before its verdict: there will never be one (015 R11).
  const early = r.verdict === "collecting" && e.stoppedAt !== null;
  send(res, 200, {
    data: {
      ...r,
      ...(early && !e.simulated
        ? { verdict: "stopped_early", resultAt: null }
        : {}),
      experiment: e,
    },
  });
}

createServer((req, res) => {
  const url = new URL(req.url ?? "/", "http://mock");
  const query = Object.fromEntries(url.searchParams);
  if (url.pathname === "/__calls") {
    // Filtered, never cleared, so parallel tests each read only their own.
    const city = url.searchParams.get("city");
    const path = url.searchParams.get("path");
    const email = url.searchParams.get("email");
    const visitor = url.searchParams.get("visitor");
    return send(
      res,
      200,
      calls.filter((c) => {
        if (city !== null) return c.query.city === city;
        if (email !== null) return c.email === email;
        if (visitor !== null) return c.visitor === visitor;
        if (path !== null) return c.path === path;
        return true;
      })
    );
  }
  const call: Call = {
    path: url.pathname,
    query,
    search: url.search,
    method: req.method ?? "GET",
    cookie: req.headers.cookie ?? "",
    visitor: req.headers["x-visitor-id"] as string | undefined,
    address: req.headers["x-real-ip"] as string | undefined,
  };
  calls.push(call);
  if (url.pathname.startsWith("/experiments/"))
    return void visitorExperiments(req, res, url.pathname);
  if (url.pathname.startsWith("/auth/"))
    return void auth(req, res, url.pathname, call);
  if (url.pathname.startsWith("/holds") || url.pathname.startsWith("/bookings"))
    return void holdsAndBookings(req, res, url.pathname, call);
  if (url.pathname.startsWith("/admin/experiments"))
    return void experiments(req, res, url.pathname, call);
  if (url.pathname === "/hotels") return search(res, query);
  const m = /^\/hotels\/([^/]+)$/.exec(url.pathname);
  if (m) return hotel(res, decodeURIComponent(m[1]), query);
  send(res, 404, { error: "not_found" });
}).listen(PORT, () => console.log(`mock API on :${PORT}`));
