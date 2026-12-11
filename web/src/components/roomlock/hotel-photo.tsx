"use client";

import { ImageIcon } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import type { Photo } from "@/fixtures/types";
import { cn } from "@/lib/utils";

/**
 * The photo slot (005 section 4, filled by 020 R10). The slot's size comes from
 * its classes, never from the image, so nothing moves when the image loads
 * (R11). `relative` positions the image inside the slot and `overflow-hidden`
 * lets the caller's rounded corners clip it. A failed load shows the
 * placeholder (R13).
 */
export function HotelPhoto({
  photo = null,
  sizes = "100vw",
  priority = false,
  className,
}: {
  photo?: Photo | null;
  sizes?: string;
  priority?: boolean;
  className?: string;
}) {
  const img = useRef<HTMLImageElement>(null);
  // The URL that failed, so a new photo for the same slot is tried again.
  const [failedUrl, setFailedUrl] = useState<string | null>(null);
  const url = photo?.url ?? null;

  // A server-rendered image can fail before React attaches onError, so check
  // once on mount: a finished image with no width never loaded (R13).
  useEffect(() => {
    const el = img.current;
    if (url && el?.complete && el.naturalWidth === 0) setFailedUrl(url);
  }, [url]);

  const showImage = photo !== null && failedUrl !== photo.url;
  return (
    <div
      data-slot="hotel-photo"
      className={cn(
        "bg-photo text-muted-foreground relative flex items-center justify-center overflow-hidden",
        className
      )}
    >
      {showImage ? (
        // A plain <img>: the files are already sized and compressed WebP, so
        // next/image's optimizer would only redo that work on the server
        // (020 section 7), and its `unoptimized` mode emits no srcset.
        // eslint-disable-next-line @next/next/no-img-element
        <img
          ref={img}
          src={photo.url}
          srcSet={`${photo.smallUrl} 640w, ${photo.url} 1280w`}
          sizes={sizes}
          alt="" // stock photos, not the real hotel; the name is next to it (R10)
          width={1280}
          height={720}
          loading={priority ? "eager" : "lazy"}
          fetchPriority={priority ? "high" : undefined}
          decoding="async"
          onError={() => setFailedUrl(photo.url)}
          className="absolute inset-0 size-full object-cover"
        />
      ) : (
        <ImageIcon className="size-7" aria-hidden />
      )}
    </div>
  );
}
