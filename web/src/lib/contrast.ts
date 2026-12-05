// WCAG contrast from OKLCH token values (spec 005 R2). Used only by tests:
// it reads globals.css, so a token change is re-checked without a browser.

export type Oklch = { l: number; c: number; h: number; alpha?: number };

/** Linear sRGB channels (not clamped) for an OKLCH colour. */
export function oklchToLinearSrgb({
  l,
  c,
  h,
}: Oklch): [number, number, number] {
  const rad = (h * Math.PI) / 180;
  const a = c * Math.cos(rad);
  const b = c * Math.sin(rad);
  const l_ = (l + 0.3963377774 * a + 0.2158037573 * b) ** 3;
  const m_ = (l - 0.1055613458 * a - 0.0638541728 * b) ** 3;
  const s_ = (l - 0.0894841775 * a - 1.291485548 * b) ** 3;
  return [
    4.0767416621 * l_ - 3.3077115913 * m_ + 0.2309699292 * s_,
    -1.2684380046 * l_ + 2.6097574011 * m_ - 0.3413193965 * s_,
    -0.0041960863 * l_ - 0.7034186147 * m_ + 1.707614701 * s_,
  ];
}

/** Gamut tolerance: a channel may sit this far outside [0, 1] (R2). */
export const GAMUT_EPSILON = 0.001;

export function inGamut(color: Oklch): boolean {
  return oklchToLinearSrgb(color).every(
    (ch) => ch >= -GAMUT_EPSILON && ch <= 1 + GAMUT_EPSILON
  );
}

export function relativeLuminance(color: Oklch): number {
  const [r, g, b] = oklchToLinearSrgb(color).map((ch) =>
    Math.min(1, Math.max(0, ch))
  );
  return 0.2126 * r + 0.7152 * g + 0.0722 * b; // channels are already linear
}

export function contrastRatio(a: Oklch, b: Oklch): number {
  const [hi, lo] = [relativeLuminance(a), relativeLuminance(b)].sort(
    (x, y) => y - x
  );
  return (hi + 0.05) / (lo + 0.05);
}

const OKLCH =
  /oklch\(\s*([\d.]+)\s+([\d.]+)\s+([\d.]+)\s*(?:\/\s*([\d.]+)\s*)?\)/g;

export function parseOklch(value: string): Oklch[] {
  return [...value.matchAll(OKLCH)].map((m) => ({
    l: Number(m[1]),
    c: Number(m[2]),
    h: Number(m[3]),
    alpha: m[4] === undefined ? undefined : Number(m[4]),
  }));
}

/** Custom properties declared directly in a CSS block body. */
export function parseTokens(block: string): Record<string, string> {
  const out: Record<string, string> = {};
  // Split by hand: the regex version backtracks on runs of "-".
  for (const decl of block.split(";")) {
    const colon = decl.indexOf(":");
    const name = decl.slice(0, colon).trim();
    if (colon > 0 && name.startsWith("--"))
      out[name.slice(2)] = decl.slice(colon + 1).trim();
  }
  return out;
}

/** The light (:root) and dark (prefers-color-scheme) token blocks of globals.css. */
export function themes(css: string): {
  light: Record<string, string>;
  dark: Record<string, string>;
} {
  const light = css.match(/^:root\s*\{([^}]*)\}/m);
  const dark = css.match(
    /@media\s*\(prefers-color-scheme:\s*dark\)\s*\{\s*:root\s*\{([^}]*)\}/
  );
  if (!light || !dark)
    throw new Error(
      "globals.css: expected a :root block and a dark :root block"
    );
  return { light: parseTokens(light[1]), dark: parseTokens(dark[1]) };
}
