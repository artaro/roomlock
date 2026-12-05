import { Card } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";

/** The hotel page's skeleton (005 R8 loading; the 006 hotel page's Suspense fallback). */
export function HotelLoading() {
  return (
    <div
      className="space-y-4"
      role="status"
      aria-busy="true"
      aria-label="Loading hotel"
    >
      <Skeleton className="aspect-[16/9] w-full rounded-xl sm:aspect-[21/9]" />
      <Skeleton className="h-8 w-2/3" />
      <Skeleton className="h-4 w-40" />
      <Skeleton className="h-16 w-full" />
      <Card className="space-y-4 p-4">
        {[0, 1, 2].map((i) => (
          <Skeleton key={i} className="h-12 w-full" />
        ))}
      </Card>
    </div>
  );
}
