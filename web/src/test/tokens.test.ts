import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";

import { describe, expect, it } from "vitest";

import {
  contrastRatio,
  inGamut,
  type Oklch,
  parseOklch,
  themes,
} from "@/lib/contrast";

const SRC = join(__dirname, "..");
const css = readFileSync(join(SRC, "app/globals.css"), "utf8");

// Text pairs (R2a, 4.5:1): [foreground token, background token].
const TEXT_PAIRS: [string, string][] = [
  ["foreground", "background"],
  ["foreground", "card"],
  ["foreground", "muted"],
  ["foreground", "secondary"],
  ["foreground", "accent"],
  ["muted-foreground", "background"],
  ["muted-foreground", "card"],
  ["muted-foreground", "muted"],
  ["background", "foreground"], // the rating chip
  ["primary-foreground", "primary"],
  ["primary", "background"],
  ["primary", "card"],
  ["primary", "muted"],
  ["primary", "primary-subtle"],
  ["urgency-foreground", "urgency"],
  ["destructive-foreground", "destructive"],
  ["destructive", "background"],
  ["destructive", "card"],
];
// Non-text pairs (R2b, 3:1): control borders and the focus ring.
const UI_PAIRS: [string, string][] = [
  ["input", "background"],
  ["input", "card"],
  ["input", "muted"],
  ["ring", "background"],
  ["ring", "card"],
  ["ring", "muted"],
  ["ring", "primary-subtle"],
];

function color(tokens: Record<string, string>, name: string): Oklch {
  const value = tokens[name];
  if (value === undefined) throw new Error(`token --${name} is missing`);
  const [c] = parseOklch(value);
  if (!c || c.alpha !== undefined)
    throw new Error(`--${name} must be one opaque oklch() value, got ${value}`);
  return c;
}

describe("tokens", () => {
  const { light, dark } = themes(css);

  it("005 R2: token pairs meet contrast in both themes", () => {
    const failures: string[] = [];
    for (const [theme, tokens] of [
      ["light", light],
      ["dark", dark],
    ] as const) {
      for (const [pairs, min] of [
        [TEXT_PAIRS, 4.5],
        [UI_PAIRS, 3],
      ] as const) {
        for (const [fg, bg] of pairs) {
          const ratio = contrastRatio(color(tokens, fg), color(tokens, bg));
          if (ratio < min)
            failures.push(
              `${theme}: --${fg} on --${bg} is ${ratio.toFixed(2)}, needs ${min}`
            );
        }
      }
    }
    expect(failures).toEqual([]);
  });

  it("005 R2: every token is inside the sRGB gamut", () => {
    const failures: string[] = [];
    for (const [theme, tokens] of [
      ["light", light],
      ["dark", dark],
    ] as const) {
      for (const [name, value] of Object.entries(tokens)) {
        for (const c of parseOklch(value))
          if (!inGamut(c)) failures.push(`${theme}: --${name} ${value}`);
      }
    }
    expect(failures).toEqual([]);
  });

  it("005 R2: the checker itself catches a low-contrast pair and an out-of-gamut colour", () => {
    expect(
      contrastRatio({ l: 0.7, c: 0, h: 0 }, { l: 1, c: 0, h: 0 })
    ).toBeLessThan(4.5);
    expect(
      contrastRatio({ l: 0, c: 0, h: 0 }, { l: 1, c: 0, h: 0 })
    ).toBeCloseTo(21, 0);
    expect(inGamut({ l: 0.478, c: 0.3, h: 267 })).toBe(false);
  });

  it("005 R1: both themes define the same tokens", () => {
    expect(Object.keys(dark).sort()).toEqual(
      Object.keys(light)
        .filter((k) => k !== "color-scheme")
        .sort()
    );
  });
});

// R1: no colour is named outside globals.css.
const UTILITIES =
  "bg text border ring outline fill stroke from via to shadow decoration divide placeholder caret accent";
const COLOURS =
  "white black slate gray zinc neutral stone red orange amber yellow lime green emerald teal cyan sky blue indigo violet purple fuchsia pink rose";
const alternation = (words: string) => words.split(" ").join("|");
const PALETTE = new RegExp(
  `\\b(${alternation(UTILITIES)})-(${alternation(COLOURS)})\\b`
);
const RULES: [string, RegExp][] = [
  ["Tailwind palette colour", PALETTE],
  ["arbitrary colour value", /-\[(#|rgb|hsl|oklch|color)/],
  ["hex colour", /(?<![\w/=.-])(?<=[:\s('"`])#[0-9a-fA-F]{3,8}\b(?![\w-])/],
  ["colour function", /\b(rgb|rgba|hsl|hsla|oklch|oklab|color)\(/],
  ["translucent ring", /\bring-ring\/\d+/],
];
// Tailwind's built-in shadows have a hard-coded black. Checked per class name
// inside string literals, so the word "shadow" in prose isn't a match.
const BUILT_IN_SHADOW =
  /^(?:[\w-]+:)*(?:drop-|inset-)?shadow(?:-(?:2xs|xs|sm|md|lg|xl|2xl))?$/;
const STRINGS = /"([^"]*)"|'([^']*)'|`([^`]*)`/g;

function exempt(path: string): boolean {
  return (
    /\.test\.tsx?$/.test(path) ||
    path === "app/globals.css" ||
    path === "lib/contrast.ts"
  );
}

function files(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) return files(p);
    return /\.(tsx?|css)$/.test(name) ? [p] : [];
  });
}

/** Lines that name a colour, as "file:line: rule: text". */
export function colourViolations(path: string, text: string): string[] {
  const out: string[] = [];
  text.split("\n").forEach((line, i) => {
    // A hex fragment in a URL or href (#add-dates, #fee) is a link, not a colour.
    const code = line.replace(/(href=|url\()\s*["'`]?[^"'`)\s]*/g, "");
    for (const [rule, re] of RULES)
      if (re.test(code)) out.push(`${path}:${i + 1}: ${rule}: ${line.trim()}`);
    const classes = [...code.matchAll(STRINGS)].flatMap((m) =>
      (m[1] ?? m[2] ?? m[3]).split(/\s+/)
    );
    if (classes.some((c) => BUILT_IN_SHADOW.test(c)))
      out.push(`${path}:${i + 1}: built-in shadow: ${line.trim()}`);
  });
  return out;
}

describe("colour rule", () => {
  it("005 R1: no colour is named outside globals.css", () => {
    const found = files(SRC)
      .map((p) => relative(SRC, p))
      .filter((p) => !exempt(p))
      .flatMap((p) => colourViolations(p, readFileSync(join(SRC, p), "utf8")));
    expect(found).toEqual([]);
  });

  it("005 R1: the scanner flags each banned form and allows the rest", () => {
    const bad = [
      'className="bg-red-500"',
      'className="text-white"',
      'className="border-slate-200"',
      'className="bg-[#fff]"',
      'className="text-[oklch(0.5_0.1_10)]"',
      'style={{ color: "#abc" }}',
      "const c = rgb(0 0 0)",
      'className="ring-ring/50"',
      'className="shadow"',
      'className="shadow-md"',
      'className="drop-shadow-lg"',
      'cn("md:shadow-sm", x)',
    ];
    const good = [
      'className="bg-primary text-primary-foreground"',
      'className="shadow-raised"',
      'href="#add-dates"',
      'className="text-transparent bg-current"',
      'className="ring-ring"',
      '<a href="/design#fee">',
      "const id = `#${slug}`",
      "<p>Cards use the raised shadow.</p>",
      'className="shadow-overlay"',
    ];
    expect(
      bad.filter((l) => colourViolations("x.tsx", l).length === 0)
    ).toEqual([]);
    expect(good.flatMap((l) => colourViolations("x.tsx", l))).toEqual([]);
  });
});
