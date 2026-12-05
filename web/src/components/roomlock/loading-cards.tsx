import { Card } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";

/** Skeleton hotel cards in the results' layout (005 R8 loading, 006 R12). */
export function LoadingCards() {
  return (
    <div
      className="space-y-3"
      role="status"
      aria-busy="true"
      aria-label="Loading hotels"
    >
      {[0, 1, 2].map((i) => (
        <Card key={i} className="flex flex-col overflow-hidden sm:flex-row">
          <Skeleton className="aspect-[16/9] rounded-none sm:aspect-auto sm:w-56" />
          <div className="flex-1 space-y-2 p-4">
            <Skeleton className="h-5 w-48" />
            <Skeleton className="h-4 w-32" />
            <Skeleton className="h-6 w-28" />
          </div>
          <div className="space-y-2 p-4 sm:flex sm:flex-col sm:items-end">
            <Skeleton className="h-6 w-24" />
            <Skeleton className="h-11 w-28" />
          </div>
        </Card>
      ))}
    </div>
  );
}
