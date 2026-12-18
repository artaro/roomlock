import { LockKeyhole } from "lucide-react";
import type { ReactNode } from "react";

/**
 * The logo links home: "/" on the real pages, the search mockup on the
 * mockups (006 R22). Real pages pass `account` (011 R6); mockups don't, so
 * they never call the API.
 */
export function SiteHeader({
  homeHref = "/design/mockups/search",
  account,
}: {
  homeHref?: string;
  account?: ReactNode;
}) {
  return (
    <header className="bg-card border-b">
      <div className="mx-auto flex min-h-14 max-w-6xl flex-wrap items-center justify-between gap-x-4 px-4 py-1">
        <a
          href={homeHref}
          className="font-display focus-visible:ring-ring inline-flex items-center gap-2 rounded-sm text-lg font-extrabold tracking-tight outline-none focus-visible:ring-[3px]"
        >
          <span className="bg-primary text-primary-foreground inline-flex size-7 items-center justify-center rounded-md">
            <LockKeyhole className="size-4" aria-hidden />
          </span>
          Roomlock
        </a>
        {account}
      </div>
    </header>
  );
}
