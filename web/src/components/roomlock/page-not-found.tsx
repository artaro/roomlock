import { SearchX } from "lucide-react";
import Link from "next/link";

import { Button } from "@/components/ui/button";

import { AccountArea } from "./account-area";
import { SiteHeader } from "./site-header";
import { EmptyState } from "./states";

/**
 * A checkout or trip URL whose id can't be one (spec 011 R9, R14). Next adds
 * noindex. A not-found page can't read its own URL, so Sign in goes to plain
 * /login (R6).
 */
export function PageNotFound() {
  return (
    <>
      <SiteHeader homeHref="/" account={<AccountArea here="/" />} />
      <main className="mx-auto max-w-xl space-y-6 px-4 py-6">
        <EmptyState
          icon={SearchX}
          level={1}
          title="Page not found"
          help="This link doesn't lead anywhere. Check it, or start a new search."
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
