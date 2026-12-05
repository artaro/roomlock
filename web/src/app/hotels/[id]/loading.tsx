import { SiteHeader } from "@/components/roomlock/site-header";
import { HotelLoading } from "@/components/roomlock/hotel-loading";

// Shown while the hotel loads (006 R15): the page streams, so this comes first.
export default function Loading() {
  return (
    <>
      <SiteHeader homeHref="/" />
      <main className="mx-auto max-w-4xl space-y-6 px-4 py-6">
        <HotelLoading />
      </main>
    </>
  );
}
