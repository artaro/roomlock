import { SearchX } from "lucide-react";
import Link from "next/link";

import { SiteHeader } from "@/components/roomlock/site-header";
import { EmptyState } from "@/components/roomlock/states";
import { Button } from "@/components/ui/button";

// An unknown or malformed hotel id (006 R16). Next adds noindex; the status is
// 200 because the page streams (spec 006, section 7).
export default function HotelNotFound() {
  return (
    <>
      <SiteHeader homeHref="/" />
      <main className="mx-auto max-w-4xl space-y-6 px-4 py-6">
        <EmptyState
          icon={SearchX}
          level={1}
          title="Hotel not found"
          help="This hotel may have been removed. Search again to find somewhere similar."
          action={
            <Button variant="outline" asChild>
              <Link href="/">Back to search</Link>
            </Button>
          }
        />
      </main>
    </>
  );
}
