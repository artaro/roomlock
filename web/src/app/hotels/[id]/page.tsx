import { ArrowLeft } from "lucide-react";
import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { Suspense } from "react";

import { AccountArea } from "@/components/roomlock/account-area";
import { HotelLoading } from "@/components/roomlock/hotel-loading";
import { HotelOverview, RoomList } from "@/components/roomlock/hotel-overview";
import { HotelPhoto } from "@/components/roomlock/hotel-photo";
import { SiteHeader } from "@/components/roomlock/site-header";
import { Alert } from "@/components/ui/alert";
import { priceVariant } from "@/lib/api/experiments";
import { loadHotel } from "@/lib/api/hotels";
import { readVisitor } from "@/lib/api/session";
import { RESERVE } from "@/lib/booking-messages";
import { fromISODate, nightsBetween } from "@/lib/dates";
import { pathWithQuery } from "@/lib/safe-next";
import {
  guestsOrDefault,
  HOTEL_ID,
  type RawParams,
  readStay,
  searchHref,
} from "@/lib/search-url";

import { HotelBar } from "./hotel-bar";
import { HotelError } from "./hotel-error";

type Props = {
  params: Promise<{ id: string }>;
  searchParams: Promise<RawParams>;
};

const osm = (lat: number, lng: number) =>
  `https://www.openstreetmap.org/?mlat=${lat}&mlon=${lng}#map=16/${lat}/${lng}`;

/** The hotel for this URL: undefined for an id that can't be one (no API call, R16). */
async function load({ params, searchParams }: Props) {
  const { id } = await params;
  const stay = readStay(await searchParams);
  if (!HOTEL_ID.test(id)) return { id, stay, result: undefined };
  // Strings only, so the page and generateMetadata share one cached call (R15).
  return {
    id,
    stay,
    result: await loadHotel(id, stay.checkIn, stay.checkOut, stay.guests),
  };
}

/** A sick API may delay the page this long for the experiment (016 R2). */
const VARIANT_TIMEOUT_MS = 300;

/**
 * The visitor's variant in the price experiment, asked for only when the page
 * can show an average: a stay of at least 2 nights (016 R2). When in doubt
 * it is undefined, and the page is as without an experiment.
 */
async function loadVariant({ params, searchParams }: Props) {
  const stay = readStay(await searchParams);
  const checkIn = fromISODate(stay.checkIn);
  const checkOut = fromISODate(stay.checkOut);
  if (!HOTEL_ID.test((await params).id) || !checkIn || !checkOut) return;
  if (nightsBetween(checkIn, checkOut) < 2) return;
  const visitor = await readVisitor();
  if (!visitor) return;
  const out = await priceVariant(visitor, { timeoutMs: VARIANT_TIMEOUT_MS });
  return out.kind === "ok" ? out.data : undefined;
}

/** The URL without `notice`: the page's own links don't carry it on (011 R8). */
function withoutNotice(params: RawParams): RawParams {
  const rest = { ...params };
  delete rest.notice;
  return rest;
}

const isNotFound = (r: Awaited<ReturnType<typeof load>>["result"]) =>
  r === undefined ||
  r.outcome.kind === "not_found" ||
  (r.outcome.kind === "invalid" && r.outcome.field === "id");

export async function generateMetadata(props: Props): Promise<Metadata> {
  const { result } = await load(props);
  if (isNotFound(result))
    return { title: "Hotel not found · Roomlock", robots: { index: false } };
  if (result!.outcome.kind === "ok")
    return { title: `${result!.outcome.data.data.name} · Roomlock` };
  return { title: "Hotel · Roomlock" };
}

/**
 * The hotel page (spec 006 R15–R21). The skeleton is a Suspense boundary
 * keyed by the URL, not a loading.tsx: with loading.tsx, Next 15.5 sometimes
 * never finished a router.push to the same page after the window had
 * scrolled (the transition stayed pending), so Update did nothing.
 */
export default async function HotelPage(props: Props) {
  const { id } = await props.params;
  const query = new URLSearchParams();
  for (const [k, v] of Object.entries(await props.searchParams)) {
    for (const x of Array.isArray(v) ? v : [v])
      if (x !== undefined) query.append(k, x);
  }
  const key = `${id}?${query}`;
  // The header sits outside the Suspense, so it renders once (011 R6).
  return (
    <>
      <SiteHeader
        homeHref="/"
        account={
          <AccountArea
            here={pathWithQuery(
              `/hotels/${id}`,
              withoutNotice(await props.searchParams)
            )}
          />
        }
      />
      <Suspense
        key={key}
        fallback={
          <main className="mx-auto max-w-4xl space-y-6 px-4 py-6">
            <HotelLoading />
          </main>
        }
      >
        <Hotel {...props} />
      </Suspense>
    </>
  );
}

async function Hotel(props: Props) {
  const [{ id, stay, result }, experiment] = await Promise.all([
    load(props),
    loadVariant(props),
  ]);
  const rawNotice = (await props.searchParams).notice;
  const notice = typeof rawNotice === "string" ? rawNotice : undefined;
  if (isNotFound(result)) notFound();
  const { outcome, staleLink } = result!;
  const guests = staleLink ? 1 : guestsOrDefault(stay.guests);
  const datesValid =
    !staleLink &&
    fromISODate(stay.checkIn) !== undefined &&
    fromISODate(stay.checkOut) !== undefined;
  const checkIn = datesValid ? stay.checkIn : undefined;
  const checkOut = datesValid ? stay.checkOut : undefined;

  if (outcome.kind !== "ok") {
    // The API failed, or rejected a field this page doesn't send.
    return (
      <main
        className="mx-auto max-w-4xl space-y-6 px-4 py-6"
        data-state="error"
      >
        <HotelError />
      </main>
    );
  }

  const { data: hotel, meta } = outcome.data;
  // Back to results: the search this page came from, without dates the API rejected (R20).
  const back = searchHref({ city: hotel.city, checkIn, checkOut, guests });
  return (
    <>
      <main className="mx-auto max-w-4xl space-y-6 px-4 py-6">
        <Link
          href={back}
          className="text-primary focus-visible:ring-ring inline-flex min-h-6 items-center gap-1 rounded-sm text-sm outline-none hover:underline focus-visible:ring-[3px]"
        >
          <ArrowLeft className="size-4" aria-hidden />
          Back to results
        </Link>
        <HotelPhoto
          photo={hotel.photo}
          sizes="(min-width: 896px) 864px, calc(100vw - 32px)"
          priority
          className="aspect-[16/9] w-full rounded-xl sm:aspect-[21/9]"
        />
        <HotelOverview hotel={hotel} mapHref={osm} />
        {staleLink && (
          <Alert>
            We couldn&apos;t use the dates or guests in this link. Choose them
            again to see prices.
          </Alert>
        )}
        <HotelBar
          key={`${id}?${checkIn}&${checkOut}&${guests}`}
          id={id}
          checkIn={checkIn}
          checkOut={checkOut}
          guests={guests}
        />
        <section aria-labelledby="rooms-heading" className="space-y-2">
          <h2
            id="rooms-heading"
            className="font-display text-lg font-extrabold"
          >
            Rooms
          </h2>
          {/* Exactly one notice=taken, from a Reserve that lost the race (011 R8). */}
          {notice === "taken" && <Alert>{RESERVE.taken}</Alert>}
          <RoomList
            rooms={hotel.roomTypes}
            nights={meta.nights}
            guests={guests}
            reserve={
              checkIn && checkOut
                ? { hotelId: hotel.id, checkIn, checkOut, guests }
                : undefined
            }
            experiment={experiment}
          />
        </section>
      </main>
    </>
  );
}
