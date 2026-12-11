import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";

import { describe, expect, it } from "vitest";

const PHOTOS_DIR = join(__dirname, "../../public/photos");

const EXPECTED_KEYS = [
  ...Array.from(
    { length: 24 },
    (_, i) => `hotel-${String(i + 1).padStart(2, "0")}`
  ),
  "room-standard-double-1",
  "room-standard-double-2",
  "room-deluxe-king-1",
  "room-deluxe-king-2",
  "room-twin-room-1",
  "room-twin-room-2",
  "room-family-suite-1",
  "room-family-suite-2",
  "room-single-room-1",
  "room-single-room-2",
];

const MAX_1280_BYTES = 200 * 1024;
const MAX_640_BYTES = 60 * 1024;
const MAX_DIR_BYTES = 5 * 1024 * 1024;
const ALLOWED_LICENCES = new Set(["Unsplash License", "Pexels License"]);

/** Reads width and height from a WebP file's RIFF/VP8(L|X) header. */
function webpDimensions(buf: Buffer): { width: number; height: number } {
  if (
    buf.length < 30 ||
    buf.toString("ascii", 0, 4) !== "RIFF" ||
    buf.toString("ascii", 8, 12) !== "WEBP"
  ) {
    throw new Error("not a valid RIFF/WEBP file");
  }
  const chunk = buf.toString("ascii", 12, 16);
  if (chunk === "VP8 ") {
    if (buf[23] !== 0x9d || buf[24] !== 0x01 || buf[25] !== 0x2a) {
      throw new Error("invalid VP8 keyframe start code");
    }
    return {
      width: buf.readUInt16LE(26) & 0x3fff,
      height: buf.readUInt16LE(28) & 0x3fff,
    };
  }
  if (chunk === "VP8L") {
    if (buf[20] !== 0x2f) {
      throw new Error("invalid VP8L signature");
    }
    const bits = buf.readUInt32LE(21);
    return {
      width: (bits & 0x3fff) + 1,
      height: ((bits >> 14) & 0x3fff) + 1,
    };
  }
  if (chunk === "VP8X") {
    const width = 1 + (buf[24] | (buf[25] << 8) | (buf[26] << 16));
    const height = 1 + (buf[27] | (buf[28] << 8) | (buf[29] << 16));
    return { width, height };
  }
  throw new Error(`unsupported WebP chunk: ${chunk}`);
}

interface CreditRow {
  key: string;
  source: string;
  photographer: string;
  licence: string;
}

function parseCredits(markdown: string): CreditRow[] {
  const rows: CreditRow[] = [];
  for (const line of markdown.split("\n")) {
    const trimmed = line.trim();
    if (!trimmed.startsWith("|") || !trimmed.endsWith("|")) continue;
    const cells = trimmed
      .slice(1, -1)
      .split("|")
      .map((c) => c.trim());
    if (cells.length !== 4) continue;
    if (cells[0] === "Key" || cells[0].startsWith("---")) continue;
    rows.push({
      key: cells[0].replace(/^`|`$/g, ""),
      source: cells[1],
      photographer: cells[2],
      licence: cells[3],
    });
  }
  return rows;
}

const CREDITS_FILE = "CREDITS.md";
const SOURCE_URL_RE = /^https:\/\/(www\.)?(unsplash\.com|pexels\.com)\//;

function checkPhotoFile(
  name: string,
  size: number,
  fullPath: string
): string[] {
  const isLarge = name.endsWith("-1280.webp");
  const wantWidth = isLarge ? 1280 : 640;
  const wantHeight = isLarge ? 720 : 360;
  const maxBytes = isLarge ? MAX_1280_BYTES : MAX_640_BYTES;
  const issues: string[] = [];

  if (size > maxBytes) {
    issues.push(`${name}: ${size} bytes exceeds ${maxBytes}`);
  }
  const { width, height } = webpDimensions(readFileSync(fullPath));
  if (width !== wantWidth || height !== wantHeight) {
    issues.push(`${name}: ${width}x${height}, want ${wantWidth}x${wantHeight}`);
  }
  return issues;
}

function checkCreditRow(row: CreditRow): string[] {
  const issues: string[] = [];
  if (!SOURCE_URL_RE.test(row.source)) {
    issues.push(`${CREDITS_FILE} ${row.key}: invalid source ${row.source}`);
  }
  if (!row.photographer) {
    issues.push(`${CREDITS_FILE} ${row.key}: missing photographer`);
  }
  if (!ALLOWED_LICENCES.has(row.licence)) {
    issues.push(`${CREDITS_FILE} ${row.key}: invalid licence ${row.licence}`);
  }
  return issues;
}

describe("photo assets", () => {
  it("020 R9: photo files have the right size, weight and credits", () => {
    const entries = readdirSync(PHOTOS_DIR);
    const expectedFiles = [
      CREDITS_FILE,
      ...EXPECTED_KEYS.flatMap((key) => [
        `${key}-1280.webp`,
        `${key}-640.webp`,
      ]),
    ];

    expect([...entries].sort()).toEqual([...expectedFiles].sort());

    const problems: string[] = [];
    let totalBytes = 0;

    for (const name of entries) {
      const fullPath = join(PHOTOS_DIR, name);
      const size = statSync(fullPath).size;
      totalBytes += size;
      if (name !== CREDITS_FILE) {
        problems.push(...checkPhotoFile(name, size, fullPath));
      }
    }

    if (totalBytes > MAX_DIR_BYTES) {
      problems.push(
        `directory total ${totalBytes} bytes exceeds ${MAX_DIR_BYTES}`
      );
    }

    const credits = parseCredits(
      readFileSync(join(PHOTOS_DIR, CREDITS_FILE), "utf8")
    );
    expect(credits.map((r) => r.key).sort()).toEqual([...EXPECTED_KEYS].sort());
    problems.push(...credits.flatMap(checkCreditRow));

    expect(problems).toEqual([]);
  });
});
