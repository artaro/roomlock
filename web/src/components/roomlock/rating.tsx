import { Star } from "lucide-react";
import { Badge } from "@/components/ui/badge";
export function Stars({ n }: { n: number }) {
  return (
    <span role="img" className="inline-flex items-center gap-0.5 text-foreground" aria-label={`${n} star hotel`}>
      {Array.from({ length: n }).map((_, i) => <Star key={i} className="size-3.5 fill-current" aria-hidden />)}
    </span>
  );
}
export function Rating({ value }: { value: number | null }) {
  if (value === null) return <Badge variant="outline" className="w-fit rounded-full">New</Badge>;
  return (
    <span className="inline-flex w-fit items-center gap-1.5">
      <span className="rounded-md bg-foreground px-1.5 py-0.5 text-sm font-bold text-background tabular-nums">{value.toFixed(1)}</span>
      <span className="text-sm font-semibold">{value >= 9 ? "Exceptional" : value >= 8 ? "Excellent" : value >= 7 ? "Very good" : "Good"}</span>
    </span>
  );
}
