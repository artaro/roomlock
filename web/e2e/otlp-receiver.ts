import { createServer } from "node:http";

// Takes the place of Tempo in the stack tests (spec 014 R8, R11, R12): it keeps
// the spans that the web app (JSON) and the Go API (protobuf) send.
//
//   GET /spans   every span so far, as ReceivedSpan[]
//   GET /raw     every byte so far, to search for private values

export type ReceivedSpan = {
  service: string;
  name: string;
  traceId: string;
  id: string;
  parentId: string;
  /** http.target: the path and query that the web app was asked for. */
  target?: string;
};

type Field = { no: number; bytes: Buffer };

/** The length-delimited fields of a protobuf message; the tests need no others. */
function fields(message: Buffer): Field[] {
  let at = 0;
  const varint = () => {
    let value = 0;
    for (let factor = 1; ; factor *= 128) {
      const byte = message[at++];
      value += (byte & 127) * factor;
      if (byte < 128) return value;
    }
  };
  const found: Field[] = [];
  while (at < message.length) {
    const tag = varint();
    const wire = tag % 8;
    if (wire === 0) varint();
    else if (wire === 1) at += 8;
    else if (wire === 5) at += 4;
    else if (wire === 2) {
      const size = varint();
      found.push({
        no: Math.floor(tag / 8),
        bytes: message.subarray(at, at + size),
      });
      at += size;
    } else throw new Error(`unexpected protobuf wire type ${wire}`);
  }
  return found;
}
const all = (message: Buffer, no: number) =>
  fields(message)
    .filter((f) => f.no === no)
    .map((f) => f.bytes);
const one = (message: Buffer, no: number) =>
  all(message, no)[0] ?? Buffer.alloc(0);

/** Field numbers: opentelemetry/proto/trace/v1/trace.proto. */
function fromProtobuf(body: Buffer): ReceivedSpan[] {
  return all(body, 1).flatMap((resourceSpans) => {
    const name = all(one(resourceSpans, 1), 1).find(
      (a) => one(a, 1).toString() === "service.name"
    );
    const service = name ? one(one(name, 2), 1).toString() : "";
    return all(resourceSpans, 2)
      .flatMap((scopeSpans) => all(scopeSpans, 2))
      .map((span) => ({
        service,
        name: one(span, 5).toString(),
        traceId: one(span, 1).toString("hex"),
        id: one(span, 2).toString("hex"),
        parentId: one(span, 4).toString("hex"),
      }));
  });
}

type Attribute = { key: string; value: { stringValue?: string } };
type JsonExport = {
  resourceSpans: {
    resource: { attributes: Attribute[] };
    scopeSpans: {
      spans: {
        name: string;
        traceId: string;
        spanId: string;
        parentSpanId?: string;
        attributes: Attribute[];
      }[];
    }[];
  }[];
};
const attribute = (attributes: Attribute[], key: string) =>
  attributes.find((a) => a.key === key)?.value.stringValue;

function fromJson(body: Buffer): ReceivedSpan[] {
  const { resourceSpans } = JSON.parse(body.toString()) as JsonExport;
  return resourceSpans.flatMap(({ resource, scopeSpans }) =>
    scopeSpans
      .flatMap(({ spans }) => spans)
      .map((s) => ({
        service: attribute(resource.attributes, "service.name") ?? "",
        name: s.name,
        traceId: s.traceId,
        id: s.spanId,
        parentId: s.parentSpanId ?? "",
        target: attribute(s.attributes, "http.target"),
      }))
  );
}

const spans: ReceivedSpan[] = [];
const raw: Buffer[] = [];

createServer((req, res) => {
  if (req.method === "GET") {
    res.end(req.url === "/raw" ? Buffer.concat(raw) : JSON.stringify(spans));
    return;
  }
  const chunks: Buffer[] = [];
  req.on("data", (chunk: Buffer) => chunks.push(chunk));
  req.on("end", () => {
    const body = Buffer.concat(chunks);
    const json = req.headers["content-type"]?.includes("json");
    raw.push(body);
    spans.push(...(json ? fromJson(body) : fromProtobuf(body)));
    res.setHeader("Content-Type", req.headers["content-type"] ?? "");
    res.end(json ? "{}" : "");
  });
}).listen(Number(process.env.OTLP_PORT));
