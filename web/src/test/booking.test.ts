import { afterEach, describe, expect, test, vi } from "vitest";

import {
  cancelTrip,
  payForHold,
  PAYMENT_TIMEOUT_MS,
  withOneRetry,
} from "@/lib/api/bookings";
import { makeApi, type Outcome } from "@/lib/api/client";
import {
  readPayFields,
  readReleaseFields,
  readReserveFields,
} from "@/lib/booking-fields";
import { EXPIRED, refundLine } from "@/lib/booking-messages";
import { announcementFor, clockLabel, timeLeft } from "@/lib/countdown";
import { stayLabel } from "@/lib/dates";
import { isId } from "@/lib/ids";

const KEY = "attempt-1"; // any string the key pattern accepts
const form = (fields: Record<string, string | string[]>) => {
  const f = new FormData();
  for (const [k, v] of Object.entries(fields))
    for (const x of Array.isArray(v) ? v : [v]) f.append(k, x);
  return f;
};

describe("011 R10", () => {
  test("011 R10: countdown maths and announcements", () => {
    expect(clockLabel(600_000)).toBe("10:00");
    expect(clockLabel(599_001)).toBe("10:00");
    expect(clockLabel(599_000)).toBe("9:59");
    expect(clockLabel(61_000)).toBe("1:01");
    expect(clockLabel(1)).toBe("0:01");
    expect(clockLabel(0)).toBe("0:00");
    expect(clockLabel(-5)).toBe("0:00");
    expect(timeLeft(600_000, 1_000)).toBe(599_000);
    expect(timeLeft(1_000, 5_000)).toBe(0);
    // Only the three moments, once each, even when a tick skips past one.
    expect(announcementFor(300_250, 300_000)).toBe("5 minutes left to pay");
    expect(announcementFor(300_000, 299_750)).toBeUndefined();
    expect(announcementFor(60_100, 59_900)).toBe("1 minute left to pay");
    expect(announcementFor(400_000, 50_000)).toBe("1 minute left to pay");
    expect(announcementFor(250, 0)).toBe(EXPIRED.title);
    expect(announcementFor(0, 0)).toBeUndefined();
    expect(announcementFor(500_000, 499_750)).toBeUndefined();
  });
});

describe("011 R12", () => {
  afterEach(() => vi.restoreAllMocks());

  /** A real client on a fake fetch that answers `statuses` in turn and records each call. */
  function fakeApi(statuses: number[], env = { API_URL: "http://api.test" }) {
    const sent: { key: string | null; body: string }[] = [];
    const fetchImpl = (async (input: RequestInfo | URL) => {
      const req = input as Request;
      sent.push({
        key: req.headers.get("Idempotency-Key"),
        body: await req.text(),
      });
      const status = statuses[Math.min(sent.length, statuses.length) - 1];
      const body =
        status < 300
          ? { data: { id: 42, status: "confirmed" } }
          : { error: "internal_error" };
      return new Response(JSON.stringify(body), {
        status,
        headers: { "Content-Type": "application/json" },
      });
    }) as typeof fetch;
    return { api: makeApi(env, fetchImpl, () => {}), sent };
  }

  test("011 R12: booking calls use a 10 second timeout", async () => {
    const timeout = vi.spyOn(AbortSignal, "timeout");
    const { api } = fakeApi([201], {
      API_URL: "http://api.test",
      API_TIMEOUT_MS: "5000",
    } as never);
    await payForHold("17", "pm_card_ok", KEY, "s", undefined, api);
    expect(PAYMENT_TIMEOUT_MS).toBe(10_000);
    expect(timeout).toHaveBeenLastCalledWith(10_000);
    // Other calls keep API_TIMEOUT_MS.
    await api.getHold("17", { session: "s" });
    expect(timeout).toHaveBeenLastCalledWith(5_000);
  });

  test("011 R12: pay retries once with the same key", async () => {
    const { api, sent } = fakeApi([500, 201]);
    const out = await payForHold("17", "pm_card_ok", KEY, "s", undefined, api);
    expect(out.kind).toBe("ok");
    expect(sent).toHaveLength(2);
    expect(sent[1]).toEqual(sent[0]);
    expect(sent[0]).toEqual({
      key: KEY,
      body: JSON.stringify({ holdId: 17, paymentMethod: "pm_card_ok" }),
    });
    // Only once: a second failure is the answer.
    const twice = fakeApi([500, 500, 201]);
    expect(
      (await payForHold("17", "pm_card_ok", KEY, "s", undefined, twice.api))
        .kind
    ).toBe("error");
    expect(twice.sent).toHaveLength(2);
    // A known answer is never retried.
    for (const status of [201, 402, 409, 404, 401, 400]) {
      let calls = 0;
      const run = async (): Promise<Outcome<unknown>> => {
        calls++;
        return status === 201
          ? { kind: "ok", status: 201, data: {} }
          : { kind: "conflict", code: "x" };
      };
      await withOneRetry(run);
      expect(calls, String(status)).toBe(1);
    }
  });
  test("011 R12: cancel uses the 10 second timeout and retries once", async () => {
    const timeout = vi.spyOn(AbortSignal, "timeout");
    const { api, sent } = fakeApi([500, 200]);
    expect((await cancelTrip("42", "s", api)).kind).toBe("ok");
    expect(timeout).toHaveBeenLastCalledWith(10_000);
    // Cancelling twice is harmless (010 R12), so the retry sends the same call.
    expect(sent).toHaveLength(2);
    expect(sent[1]).toEqual(sent[0]);
    const twice = fakeApi([500, 500, 200]);
    expect((await cancelTrip("42", "s", twice.api)).kind).toBe("error");
    expect(twice.sent).toHaveLength(2);
  });
});

describe("011 R14", () => {
  test("011 R14: refund lines", () => {
    expect(refundLine({ refund: null, totalPrice: "6336.00" })).toBe(
      "No refund: this room didn't have free cancellation."
    );
    expect(refundLine({ refund: null, totalPrice: "0.00" })).toBeNull();
    expect(
      refundLine({
        refund: { amount: "6336.00", status: "pending" },
        totalPrice: "6336.00",
      })
    ).toBe("Your refund of ฿6,336 is on its way.");
    expect(
      refundLine({
        refund: { amount: "1200.50", status: "succeeded" },
        totalPrice: "1200.50",
      })
    ).toBe("Refunded ฿1,200.50.");
  });

  test("011 R14: stay dates read from the strings in any time zone", () => {
    // No Date is made from the string, so no time zone can shift the day (P8).
    expect(stayLabel("2026-12-24", "2026-12-27")).toBe("24 Dec – 27 Dec 2026");
    expect(stayLabel("2026-12-31", "2027-01-02")).toBe(
      "31 Dec 2026 – 2 Jan 2027"
    );
    expect(stayLabel("2027-03-01", "2027-03-02")).toBe("1 Mar – 2 Mar 2027");
  });
});

describe("011 R17", () => {
  const stay = { checkIn: "2027-01-15", checkOut: "2027-01-17", guests: "2" };
  const reserve = {
    hotelId: "1",
    roomTypeId: "11",
    idempotencyKey: KEY,
    ...stay,
  };

  test("011 R17: booking form fields need exactly one valid value", () => {
    expect(readReserveFields(form(reserve))).toEqual({
      hotelId: "1",
      roomTypeId: "11",
      key: KEY,
      ...stay,
    });
    const bad: Record<string, string | string[]>[] = [
      { hotelId: "0" },
      { hotelId: "9223372036854775808" },
      { roomTypeId: ["11", "12"] },
      { roomTypeId: "1e3" },
      { checkIn: "2027-02-30" },
      { checkOut: "17/01/2027" },
      { guests: "0" },
      { guests: "11" },
      { guests: "02" },
      { idempotencyKey: "" },
      { idempotencyKey: "a".repeat(129) },
      { idempotencyKey: "has space" },
    ];
    for (const b of bad)
      expect(
        readReserveFields(form({ ...reserve, ...b })),
        JSON.stringify(b)
      ).toBeUndefined();
    expect(readReserveFields(form({ ...reserve, guests: "10" }))).toBeDefined();
    expect(
      readReserveFields(form({ ...reserve, hotelId: "9223372036854775807" }))
    ).toBeDefined();

    const pay = {
      holdId: "17",
      paymentMethod: "pm_card_ok",
      idempotencyKey: KEY,
    };
    expect(readPayFields(form(pay))).toEqual({
      holdId: "17",
      paymentMethod: "pm_card_ok",
      key: KEY,
    });
    for (const pm of [
      "pm_card_declined",
      "pm_card_insufficient_funds",
      "pm_card_timeout",
      "pm_provider_down",
    ])
      expect(readPayFields(form({ ...pay, paymentMethod: pm }))).toBeDefined();
    for (const pm of [
      "pm_card_evil",
      "",
      "PM_CARD_OK",
      ["pm_card_ok", "pm_card_ok"],
    ])
      expect(
        readPayFields(form({ ...pay, paymentMethod: pm })),
        String(pm)
      ).toBeUndefined();

    const release = { holdId: "17", hotelId: "1", ...stay };
    expect(readReleaseFields(form(release))).toEqual(release);
    expect(
      readReleaseFields(form({ ...release, holdId: "-1" }))
    ).toBeUndefined();
  });

  test("011 R17: ids are positive int64 strings", () => {
    for (const ok of ["1", "42", "9223372036854775807"])
      expect(isId(ok)).toBe(true);
    for (const bad of [
      "0",
      "01",
      "-1",
      "1.5",
      "abc",
      "",
      "9223372036854775808",
      "99999999999999999999",
    ])
      expect(isId(bad), bad).toBe(false);
  });
});

describe("011 R17 actions", () => {
  test("011 R17: pay action refuses bad fields even with no previous state", async () => {
    const { payAction } = await import("@/app/checkout/[holdId]/actions");
    const out = await payAction(
      null as never,
      form({ holdId: "abc", paymentMethod: "pm_card_ok" })
    );
    expect(out).toEqual({ n: 1, key: "", error: "lostTouch" });
  });
});
