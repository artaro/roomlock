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
  hotelAvailable,
  hotelNoDates,
  hotelNoFit,
} from "../src/fixtures/hotel.ts";
import {
  searchEmpty,
  searchLastPage,
  searchResults,
} from "../src/fixtures/search.ts";

const PORT = Number(process.env.MOCK_API_PORT ?? 3124);
type Call = {
  path: string;
  query: Record<string, string>;
  search: string;
  method: string;
  cookie: string;
  /** The email of a sign-up or sign-in, so a test finds its own call. */
  email?: string;
};
const calls: Call[] = [];
const flakyFailed = new Set<string>(); // Flaky cities whose first Load more already failed
const onceFailed = new Set<string>(); // Onceerror cities whose first search already failed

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
  // The path's id, so each test can use its own hotel and count its own calls.
  send(res, 200, { ...base, data: { ...base.data, id: n } }, slow ? 1500 : 0);
}

// ---- Spec 011: accounts. The email's first word (before "-" or "@") picks
// the behaviour, the rest makes it unique to a test:
//   signup: taken → 409, error → 500, nocookie → 201 without Set-Cookie
//   login:  error → 500; any password but PASSWORD → 401
//   me:     meerror → 500;   logout: stuck → 500
const PASSWORD = "correct horse battery";
const sessions = new Map<string, string>(); // token → email
const kindOf = (email: string) => email.split(/[-@]/)[0].toLowerCase();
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
  data: { id: 7, email, role: "guest", createdAt: "2026-12-01T09:00:00Z" },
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

createServer((req, res) => {
  const url = new URL(req.url ?? "/", "http://mock");
  const query = Object.fromEntries(url.searchParams);
  if (url.pathname === "/__calls") {
    // Filtered, never cleared, so parallel tests each read only their own.
    const city = url.searchParams.get("city");
    const path = url.searchParams.get("path");
    return send(
      res,
      200,
      calls.filter((c) => {
        if (city !== null) return c.query.city === city;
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
  };
  calls.push(call);
  if (url.pathname.startsWith("/auth/"))
    return void auth(req, res, url.pathname, call);
  if (url.pathname === "/hotels") return search(res, query);
  const m = /^\/hotels\/([^/]+)$/.exec(url.pathname);
  if (m) return hotel(res, decodeURIComponent(m[1]), query);
  send(res, 404, { error: "not_found" });
}).listen(PORT, () => console.log(`mock API on :${PORT}`));
