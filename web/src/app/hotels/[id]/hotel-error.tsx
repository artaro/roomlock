"use client";
import * as React from "react";
import { useRouter } from "next/navigation";
import { ServerCrash } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ErrorState } from "@/components/roomlock/states";
import { HotelLoading } from "@/components/roomlock/hotel-loading";

/** The hotel error state (006 R18): Try again refreshes in place, with the skeleton meanwhile. */
export function HotelError() {
  const router = useRouter();
  const [pending, startTransition] = React.useTransition();
  if (pending) return <HotelLoading />;
  return (
    <>
      <h1 className="sr-only">Hotel</h1>
      <ErrorState
        icon={ServerCrash}
        title="We couldn't load this hotel"
        help="Something went wrong on our side."
        action={<Button onClick={() => startTransition(() => router.refresh())}>Try again</Button>}
      />
    </>
  );
}
