import { Star } from "lucide-react";

import { Badge } from "@/components/ui/badge";

export function Stars({ n }: { n: number }) {
  return (
    <span
      role="img"
      className="text-foreground inline-flex shrink-0 items-center gap-0.5"
      aria-label={`${n} star hotel`}
    >
      {Array.from({ length: n }).map((_, i) => (
        <Star key={i} className="size-3.5 fill-current" aria-hidden />
      ))}
    </span>
  );
}

function ratingWord(v: number): string | null {
  if (v >= 9) return "Exceptional";
  if (v >= 8) return "Excellent";
  if (v >= 7) return "Very good";
  if (v >= 6) return "Good";
  return null;
}

/** Guest rating out of 10 (005 R9): null is "New"; 0 is a real score. */
export function Rating({ value }: { value: number | null }) {
  if (value === null)
    return (
      <Badge variant="outline" className="w-fit rounded-full">
        New
      </Badge>
    );
  const word = ratingWord(value);
  return (
    <span className="inline-flex w-fit items-center gap-1.5">
      <span className="bg-foreground text-background rounded-md px-1.5 py-0.5 text-sm font-bold tabular-nums">
        {value.toFixed(1)}
        <span className="sr-only"> out of 10</span>
      </span>
      {word && <span className="text-sm font-semibold">{word}</span>}
    </span>
  );
}
