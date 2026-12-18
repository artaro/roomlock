"use client";
import { useRouter } from "next/navigation";
import { useEffect, useState } from "react";

export const FAST_MS = 3_000;
export const FAST_FOR_MS = 60_000;
export const SLOW_MS = 15_000;
export const STOP_AFTER_MS = 6 * 60_000;

/**
 * While a booking is pending, re-renders the page from the server: every
 * 3 s for the first minute, then every 15 s, and gives up after 6 minutes
 * (spec 011 R14). The page drops this component once the status changes,
 * which stops the polling.
 */
export function PollPending() {
  const router = useRouter();
  const [gaveUp, setGaveUp] = useState(false);
  useEffect(() => {
    const start = performance.now();
    let timer: ReturnType<typeof setTimeout>;
    const tick = () => {
      const elapsed = performance.now() - start;
      if (elapsed >= STOP_AFTER_MS) return setGaveUp(true);
      router.refresh();
      schedule();
    };
    const schedule = () => {
      const elapsed = performance.now() - start;
      const wait = elapsed < FAST_FOR_MS ? FAST_MS : SLOW_MS;
      timer = setTimeout(tick, Math.min(wait, STOP_AFTER_MS - elapsed));
    };
    schedule();
    return () => clearTimeout(timer);
  }, [router]);
  return (
    <p role="status" className="text-muted-foreground text-sm">
      {gaveUp
        ? "This is taking longer than usual. Check My trips later; you won't be charged twice."
        : ""}
    </p>
  );
}
