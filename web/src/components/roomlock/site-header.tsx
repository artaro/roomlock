import { LockKeyhole } from "lucide-react";
/** The logo links home: "/" on the real pages, the search mockup on the mockups (006 R22). */
export function SiteHeader({
  homeHref = "/design/mockups/search",
}: {
  homeHref?: string;
}) {
  return (
    <header className="bg-card border-b">
      <div className="mx-auto flex h-14 max-w-6xl items-center px-4">
        <a
          href={homeHref}
          className="font-display focus-visible:ring-ring inline-flex items-center gap-2 rounded-sm text-lg font-extrabold tracking-tight outline-none focus-visible:ring-[3px]"
        >
          <span className="bg-primary text-primary-foreground inline-flex size-7 items-center justify-center rounded-md">
            <LockKeyhole className="size-4" aria-hidden />
          </span>
          Roomlock
        </a>
      </div>
    </header>
  );
}
