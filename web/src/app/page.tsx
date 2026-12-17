import type { Metadata } from "next";
import Link from "next/link";
import { connection } from "next/server";

import { AccountArea } from "@/components/roomlock/account-area";
import { PopularCities } from "@/components/roomlock/popular-cities";
import { SiteHeader } from "@/components/roomlock/site-header";

import { SearchBox } from "./search-box";

export const metadata: Metadata = { title: "Roomlock: find a room" };

// The home page (006 R22). Dynamic, so the popular cities' dates follow the
// clock rather than the day of the build.
export default async function Home() {
  await connection();
  return (
    <>
      <SiteHeader homeHref="/" account={<AccountArea here="/" />} />
      <main className="mx-auto max-w-6xl space-y-10 px-4 py-10 sm:py-16">
        <div className="space-y-2 text-center">
          <h1 className="font-display text-3xl font-extrabold tracking-tight sm:text-4xl">
            Find a room
          </h1>
          <p className="text-muted-foreground">
            Hotels across Asia, with live availability for your dates.
          </p>
        </div>
        <SearchBox values={{ city: "", guests: 2 }} />
        <PopularCities now={new Date()} />
      </main>
      <footer className="text-muted-foreground mx-auto max-w-6xl px-4 pb-10 text-center text-sm">
        Built spec by spec.{" "}
        <Link
          href="/design"
          className="text-primary focus-visible:ring-ring inline-flex min-h-6 items-center rounded-sm underline-offset-4 outline-none hover:underline focus-visible:ring-[3px]"
        >
          See the design system
        </Link>
      </footer>
    </>
  );
}
