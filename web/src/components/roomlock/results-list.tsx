import { Button } from "@/components/ui/button";
import type { SearchResponse } from "@/fixtures/types";

import { HotelCard } from "./hotel-card";

/** Search results; "Load more" only while there is a next page (005 R9). */
export function ResultsList({ response }: { response: SearchResponse }) {
  const { data, meta } = response;
  return (
    <>
      <ul className="space-y-3">
        {data.map((h) => (
          <li key={h.id}>
            <HotelCard hotel={h} nights={meta.nights} />
          </li>
        ))}
      </ul>
      {meta.nextCursor !== null && (
        <div className="flex justify-center pt-2">
          <Button variant="outline">Load more</Button>
        </div>
      )}
    </>
  );
}
