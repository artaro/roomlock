"use client";
import { type ReactNode, useEffect, useRef } from "react";

import type { PriceVariant } from "@/lib/experiments";

/**
 * Reports, once, that all of its price was inside the window (spec 016 R4).
 * Nothing waits for the answer, and a failure is neither shown nor retried:
 * the next hotel page reports again.
 */
export function SeenPrice({
  experimentKey,
  variant,
  children,
}: PriceVariant & { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const observer = new IntersectionObserver(
      (entries) => {
        if (!entries.some((e) => e.intersectionRatio >= 1)) return;
        observer.disconnect();
        fetch("/exposures", {
          method: "POST",
          keepalive: true, // survives a press on Reserve
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ experimentKey, variant }),
        }).catch(() => {});
      },
      { threshold: 1 }
    );
    observer.observe(ref.current!);
    return () => observer.disconnect();
  }, [experimentKey, variant]);
  return <div ref={ref}>{children}</div>;
}
