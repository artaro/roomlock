import { LockKeyhole } from "lucide-react";
/** The logo links home: "/" on the real pages, the search mockup on the mockups (006 R22). */
export function SiteHeader({ homeHref = "/design/mockups/search" }: { homeHref?: string }) {
  return (
    <header className="border-b bg-card">
      <div className="mx-auto flex h-14 max-w-6xl items-center px-4">
        <a href={homeHref} className="inline-flex items-center gap-2 rounded-sm font-display text-lg font-extrabold tracking-tight outline-none focus-visible:ring-[3px] focus-visible:ring-ring">
          <span className="inline-flex size-7 items-center justify-center rounded-md bg-primary text-primary-foreground"><LockKeyhole className="size-4" aria-hidden /></span>
          Roomlock
        </a>
      </div>
    </header>
  );
}
