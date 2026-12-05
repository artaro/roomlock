import { POPULAR_CITIES } from "@/lib/cities";
import { utcDayPlus } from "@/lib/dates";
import { searchHref } from "@/lib/search-url";

/** Links to a 2-night search for 2 guests from today + 14 in UTC (006 R22). */
export function PopularCities({
  now,
  headingLevel = "h2",
}: {
  now: Date;
  headingLevel?: "h2" | "h3";
}) {
  const Heading = headingLevel;
  const checkIn = utcDayPlus(now, 14);
  const checkOut = utcDayPlus(now, 16);
  return (
    <nav aria-labelledby="popular-cities" className="space-y-3">
      <Heading
        id="popular-cities"
        className="text-muted-foreground text-center text-sm font-semibold"
      >
        Popular cities
      </Heading>
      <ul className="flex flex-wrap justify-center gap-2">
        {POPULAR_CITIES.map((city) => (
          <li key={city}>
            <a
              href={searchHref({ city, checkIn, checkOut, guests: 2 })}
              className="border-input bg-card hover:bg-accent focus-visible:ring-ring inline-flex h-9 items-center rounded-full border px-4 text-sm font-medium outline-none focus-visible:ring-[3px]"
            >
              {city}
            </a>
          </li>
        ))}
      </ul>
    </nav>
  );
}
