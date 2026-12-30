import { once } from "node:events";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";

import { ROOT_CONTEXT, trace, TraceFlags } from "@opentelemetry/api";
import { afterEach, describe, expect, test, vi } from "vitest";

import { searchResults } from "@/fixtures/search";
import { makeApi } from "@/lib/api/client";
import { startTracing } from "@/lib/tracing";

const SEARCH = {
  city: "Bangkok",
  checkIn: "2027-01-15",
  checkOut: "2027-01-17",
  guests: "2",
};

/** What src/middleware.ts gives a page request: without it, nothing is recorded. */
const pageRequest = () =>
  trace.setSpanContext(ROOT_CONTEXT, {
    traceId: crypto.randomUUID().replaceAll("-", ""),
    spanId: crypto.randomUUID().slice(-12).padStart(16, "1"),
    traceFlags: TraceFlags.SAMPLED,
    isRemote: true,
  });

const servers: ReturnType<typeof createServer>[] = [];
afterEach(() => servers.splice(0).forEach((s) => s.close()));

/** Takes the place of Tempo and counts what is sent to it. */
async function receiver() {
  const seen = { posts: 0, paths: new Set<string>() };
  const server = createServer((req, res) => {
    seen.posts++;
    seen.paths.add(req.url ?? "");
    res.end("{}");
  });
  servers.push(server);
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const { port } = server.address() as AddressInfo;
  return { seen, host: `127.0.0.1:${port}` };
}

describe("tracing", () => {
  test("014 R7: API calls and their log line carry the request ID", async () => {
    const tracer = startTracing({}).getTracer("test");
    const log = vi.fn();
    const sent: Request[] = [];
    const answers = [
      () => Response.json(searchResults),
      () => new Response("broken", { status: 500 }),
      () => {
        throw new TypeError("no connection");
      },
    ];
    const api = makeApi(
      { API_URL: "http://api.test" },
      (async (request: Request) => {
        sent.push(request);
        return answers[sent.length - 1]();
      }) as typeof fetch,
      log
    );
    const ids: string[] = [];
    // Each page is a span; the second makes its two calls at the same time.
    const page = (run: () => Promise<unknown>) =>
      tracer.startActiveSpan("page", {}, pageRequest(), async (span) => {
        const { traceId, spanId } = span.spanContext();
        ids.push(`00-${traceId}-${spanId}-01`);
        await run();
        span.end();
      });
    await page(() => api.searchHotels(SEARCH));
    await page(() =>
      Promise.all([api.searchHotels(SEARCH), api.getHotel("7", {})])
    );

    expect(ids[0]).toMatch(/^00-[\da-f]{32}-[\da-f]{16}-01$/);
    expect(ids[1].slice(0, 35)).not.toBe(ids[0].slice(0, 35));
    expect(sent.map((r) => r.headers.get("traceparent"))).toEqual([
      ids[0],
      ids[1],
      ids[1],
    ]);
    const requestId = ids[1].split("-")[1];
    const lines = log.mock.calls.map(([line]) => line);
    expect(lines.map((l) => l.operation).sort()).toEqual([
      "getHotel",
      "searchHotels",
    ]);
    for (const line of lines)
      expect(line).toMatchObject({
        msg: "api call failed",
        request_id: requestId,
      });
  });

  test("014 R14: a malformed endpoint sends no traces", async () => {
    const { seen, host } = await receiver();
    const run = async (endpoint: string | undefined) => {
      const log = vi.fn();
      const provider = startTracing(
        { OTEL_EXPORTER_OTLP_ENDPOINT: endpoint },
        log
      );
      const before = seen.posts;
      for (let i = 0; i < 3; i++)
        provider.getTracer("test").startSpan("page", {}, pageRequest()).end();
      await provider.forceFlush();
      return { log, sent: seen.posts - before };
    };

    const good = await run(`http://${host}`);
    expect(good.sent).toBe(1);
    expect([...seen.paths]).toEqual(["/v1/traces"]);
    expect(good.log).not.toHaveBeenCalled();
    for (const unset of [undefined, ""]) {
      const { log, sent } = await run(unset);
      expect(sent).toBe(0);
      expect(log).not.toHaveBeenCalled();
    }
    for (const bad of [
      " ",
      host,
      `ftp://${host}`,
      `HTTP://${host}`,
      "http://",
      "http://:4318",
      `http://${host}/`,
      `http://${host}/v1/traces`,
      `http://${host}?a=b`,
      `http://${host}#a`,
      `http://user:hunter2@${host}`,
      ` http://${host}`,
      "http://127.0.0.1:",
      "http://127.0.0.1:0",
      "http://127.0.0.1:04318",
      "http://127.0.0.1:65536",
    ]) {
      const { log, sent } = await run(bad);
      expect(sent, bad).toBe(0);
      expect(log, bad).toHaveBeenCalledTimes(1);
      expect(JSON.stringify(log.mock.calls), bad).toContain(
        "OTEL_EXPORTER_OTLP_ENDPOINT"
      );
      expect(JSON.stringify(log.mock.calls), bad).not.toContain("hunter2");
    }
  });
});
