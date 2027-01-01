import { headers } from "next/headers";
import Link from "next/link";

import { Button } from "@/components/ui/button";
import { COUNTED_PAGE_HEADER, readConsent } from "@/lib/visitor";

/**
 * Asks before the first visitor ID (spec 017 R22), on the pages that count
 * visitors and until the visitor has chosen. It is part of the page and doesn't
 * float, because it could then hide the price that 016 R4 counts as seen.
 */
export async function ConsentBanner() {
  const request = await headers();
  const page = request.get(COUNTED_PAGE_HEADER);
  if (!page) return null;
  if (readConsent(request.get("cookie") ?? "")) return null;
  return (
    <section
      aria-labelledby="consent-heading"
      className="bg-primary-subtle border-b"
    >
      <div className="mx-auto flex max-w-6xl flex-wrap items-center gap-x-6 gap-y-3 px-4 py-4">
        <div className="min-w-0 flex-1 basis-80 space-y-1 text-sm">
          <h2 id="consent-heading" className="text-base font-bold">
            Can we count your visit?
          </h2>
          <p>
            We test designs. If you allow it, we keep a random ID in a cookie
            for 180 days, and note which design you saw and whether you booked.
            The site works the same either way.{" "}
            <Link
              href="/privacy"
              prefetch={false}
              className="text-primary font-medium underline underline-offset-4"
            >
              Privacy
            </Link>
          </p>
        </div>
        <form
          action="/consent"
          method="post"
          className="grid grid-cols-2 gap-3"
        >
          <input type="hidden" name="page" value={page} />
          <Button variant="outline" name="consent" value="allow">
            Allow
          </Button>
          <Button variant="outline" name="consent" value="no">
            No thanks
          </Button>
        </form>
      </div>
    </section>
  );
}
