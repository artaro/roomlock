import {
  AlertCircle,
  Heart,
  Info,
  SlidersHorizontal,
  Star,
} from "lucide-react";
import { SearchX, ServerCrash } from "lucide-react";
import type { Metadata } from "next";

import {
  FiltersPanel,
  FiltersSheet,
} from "@/components/roomlock/filters-panel";
import { GuestsStepper } from "@/components/roomlock/guests-stepper";
import { HotelCard } from "@/components/roomlock/hotel-card";
import { HotelPhoto } from "@/components/roomlock/hotel-photo";
import { PerkBadges } from "@/components/roomlock/perk-badges";
import { Price } from "@/components/roomlock/price";
import { PriceRangeInput } from "@/components/roomlock/price-range-input";
import { Rating } from "@/components/roomlock/rating";
import { RoomTypeRow } from "@/components/roomlock/room-type-row";
import { SearchSummary } from "@/components/roomlock/search-summary";
import { EmptyState, ErrorState } from "@/components/roomlock/states";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetTitle,
  SheetTrigger,
} from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { ToggleChip } from "@/components/ui/toggle";
import { hotelAvailable, hotelNoDates } from "@/fixtures/hotel";
import { BROKEN_PHOTO, SEARCH_VALUES, searchResults } from "@/fixtures/search";

import {
  CalendarDemo,
  DateRangePickerDemos,
  PopoverDemo,
  SearchFormDemo,
} from "./demos";

// The component gallery (spec 005 R4). Every section has an id, so
// /design#button links straight to it. Not for search engines.
export const metadata: Metadata = {
  title: "Design system · Roomlock",
  robots: { index: false },
};

const TOKENS = [
  "background",
  "foreground",
  "card",
  "muted",
  "muted-foreground",
  "primary",
  "primary-foreground",
  "primary-subtle",
  "secondary",
  "accent",
  "urgency",
  "urgency-foreground",
  "destructive",
  "destructive-foreground",
  "border",
  "input",
  "ring",
  "photo",
];

const SECTIONS = [
  ["tokens", "Colour tokens"],
  ["type", "Type scale"],
  ["button", "Button"],
  ["badge", "Badge"],
  ["input", "Input and Label"],
  ["checkbox", "Checkbox"],
  ["toggle-chip", "ToggleChip"],
  ["select", "Select"],
  ["popover", "Popover"],
  ["calendar", "Calendar"],
  ["card", "Card and Separator"],
  ["skeleton", "Skeleton"],
  ["alert", "Alert"],
  ["sheet", "Sheet"],
  ["date-range-picker", "DateRangePicker"],
  ["guests-stepper", "GuestsStepper"],
  ["price-range-input", "PriceRangeInput"],
  ["search-form", "SearchForm"],
  ["search-summary", "SearchSummary"],
  ["filters-panel", "FiltersPanel"],
  ["hotel-card", "HotelCard"],
  ["hotel-photo", "HotelPhoto"],
  ["room-type-row", "RoomTypeRow"],
  ["price-rating", "Price and Rating"],
  ["states", "EmptyState and ErrorState"],
] as const;

const title = Object.fromEntries(SECTIONS) as Record<
  (typeof SECTIONS)[number][0],
  string
>;

function Section({
  id,
  children,
}: {
  id: keyof typeof title;
  children: React.ReactNode;
}) {
  return (
    <section aria-labelledby={id} className="space-y-4 border-t py-8">
      <h2 id={id} className="text-lg font-semibold">
        <a href={`#${id}`} className="hover:underline">
          {title[id]}
        </a>
      </h2>
      {children}
    </section>
  );
}

export default function DesignPage() {
  return (
    <main className="mx-auto max-w-5xl px-4 py-8">
      <h1 className="text-3xl font-bold">Design system</h1>
      <p className="text-muted-foreground mt-2 max-w-prose">
        Harbour tokens and components from spec 005. Switch your OS to dark mode
        to see the dark theme.
      </p>
      <nav
        aria-label="Sections"
        className="mt-4 flex flex-wrap gap-x-4 gap-y-2 text-sm"
      >
        {SECTIONS.map(([id, t]) => (
          <a
            key={id}
            href={`#${id}`}
            className="text-primary underline-offset-4 hover:underline"
          >
            {t}
          </a>
        ))}
      </nav>

      <Section id="tokens">
        <ul className="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-6">
          {TOKENS.map((t) => (
            <li key={t} className="space-y-1.5">
              <div
                className="h-12 rounded-md border"
                style={{ background: `var(--${t})` }}
              />
              <code className="text-muted-foreground text-xs">--{t}</code>
            </li>
          ))}
        </ul>
      </Section>

      <Section id="type">
        <div className="space-y-3">
          <p className="font-display text-4xl font-extrabold tracking-tight">
            Riverside Teak House
          </p>
          <p className="font-display text-2xl font-bold">4 stays in Bangkok</p>
          <p className="font-display text-xl font-bold">Garden Double</p>
          <p>Breakfast is served on the river terrace every morning.</p>
          <p className="text-muted-foreground text-sm">
            Up to 2 guests · total, 2 nights
          </p>
          <p className="font-display text-2xl font-bold tabular-nums">฿6,336</p>
        </div>
      </Section>

      <Section id="button">
        <div className="flex flex-wrap items-center gap-3">
          <Button>Search</Button>
          <Button variant="secondary">Secondary</Button>
          <Button variant="outline">See rooms</Button>
          <Button variant="ghost">Ghost</Button>
          <Button variant="destructive">Cancel hold</Button>
          <Button variant="link">Link</Button>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <Button size="sm">Small</Button>
          <Button>Default</Button>
          <Button size="lg">Large</Button>
          <Button size="icon" variant="outline" aria-label="Save to favourites">
            <Heart />
          </Button>
          <Button disabled>Disabled</Button>
          <Button loading>Reserving</Button>
        </div>
      </Section>

      <Section id="badge">
        <div className="flex flex-wrap gap-3">
          <Badge>Default</Badge>
          <Badge variant="secondary">Secondary</Badge>
          <Badge variant="urgency">Only 2 left</Badge>
          <Badge variant="outline">New</Badge>
        </div>
      </Section>

      <Section id="input">
        <div className="grid gap-6 sm:grid-cols-2">
          <div className="grid gap-1.5">
            <Label htmlFor="in-default">City</Label>
            <Input id="in-default" placeholder="Where are you going?" />
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="in-help">City</Label>
            <Input
              id="in-help"
              defaultValue="Bangkok"
              aria-describedby="in-help-text"
            />
            <p id="in-help-text" className="text-muted-foreground text-xs">
              The city name in English.
            </p>
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="in-invalid">Min price</Label>
            <Input
              id="in-invalid"
              defaultValue="1,500"
              aria-invalid="true"
              aria-describedby="in-invalid-text"
            />
            <p id="in-invalid-text" className="text-destructive text-xs">
              Enter an amount like 1500 or 1500.50
            </p>
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="in-disabled">Disabled</Label>
            <Input id="in-disabled" disabled defaultValue="Chiang Mai" />
          </div>
        </div>
      </Section>

      <Section id="checkbox">
        <div className="flex flex-wrap items-center gap-6">
          <div className="flex items-center gap-2">
            <Checkbox id="cb-off" />
            <Label htmlFor="cb-off">Unchecked</Label>
          </div>
          <div className="flex items-center gap-2">
            <Checkbox id="cb-on" defaultChecked />
            <Label htmlFor="cb-on">Checked</Label>
          </div>
          <div className="flex items-center gap-2">
            <Checkbox id="cb-disabled" disabled />
            <Label htmlFor="cb-disabled">Disabled</Label>
          </div>
        </div>
      </Section>

      <Section id="toggle-chip">
        <div className="flex flex-wrap gap-2" role="group" aria-label="Stars">
          <ToggleChip defaultPressed>
            <Star aria-hidden />5 stars
          </ToggleChip>
          <ToggleChip>
            <Star aria-hidden />4 stars
          </ToggleChip>
          <ToggleChip disabled>
            <Star aria-hidden />3 stars
          </ToggleChip>
        </div>
      </Section>

      <Section id="select">
        <div className="grid max-w-md gap-1.5">
          <Label htmlFor="sort">Sort by</Label>
          <Select defaultValue="rating">
            <SelectTrigger id="sort">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="rating">Best rated</SelectItem>
              <SelectItem value="price_asc">Price, low to high</SelectItem>
              <SelectItem value="price_desc">Price, high to low</SelectItem>
            </SelectContent>
          </Select>
          <p className="text-muted-foreground text-xs">
            Open it to see the menu; it covers the page while open.
          </p>
        </div>
      </Section>

      <Section id="popover">
        <PopoverDemo />
      </Section>

      <Section id="calendar">
        <p className="text-muted-foreground text-sm">
          A range from 15 to 17 January 2027; days before 5 January are
          disabled.
        </p>
        <CalendarDemo />
      </Section>

      <Section id="card">
        <Card className="max-w-md p-5">
          <p className="font-display text-lg font-bold">Riverside Teak House</p>
          <p className="text-muted-foreground text-sm">Bangkok · 4 stars</p>
          <Separator className="my-4" />
          <p className="text-sm">Cards use the raised shadow and no border.</p>
        </Card>
      </Section>

      <Section id="skeleton">
        <div className="max-w-md space-y-2" aria-hidden>
          <Skeleton className="h-4 w-64" />
          <Skeleton className="h-4 w-40" />
          <Skeleton className="h-28 w-full rounded-xl" />
        </div>
      </Section>

      <Section id="alert">
        <div className="max-w-xl space-y-3">
          <Alert>
            <Info aria-hidden />
            <AlertTitle>Prices are totals</AlertTitle>
            <AlertDescription>
              Every price is for the whole stay.
            </AlertDescription>
          </Alert>
          <Alert variant="destructive">
            <AlertCircle aria-hidden />
            <AlertTitle>Search failed</AlertTitle>
            <AlertDescription>
              Something went wrong on our side. Try again.
            </AlertDescription>
          </Alert>
        </div>
      </Section>

      <Section id="sheet">
        <Sheet>
          <SheetTrigger asChild>
            <Button variant="outline">
              <SlidersHorizontal aria-hidden />
              Filters
            </Button>
          </SheetTrigger>
          <SheetContent>
            <SheetTitle className="font-display text-lg font-bold">
              Filters
            </SheetTitle>
            <SheetDescription className="text-muted-foreground mt-1 text-sm">
              On phones, filters open from the bottom.
            </SheetDescription>
            <div
              className="mt-4 flex flex-wrap gap-2"
              role="group"
              aria-label="Stars"
            >
              <ToggleChip>5 stars</ToggleChip>
              <ToggleChip>4 stars</ToggleChip>
            </div>
          </SheetContent>
        </Sheet>
      </Section>
      <Section id="date-range-picker">
        <p className="text-muted-foreground max-w-prose text-sm">
          Open any of them to see the calendar. Days before 5 January 2027 are
          disabled here, so the page looks the same every day.
        </p>
        <DateRangePickerDemos />
      </Section>

      <Section id="guests-stepper">
        <div className="grid max-w-3xl gap-4 sm:grid-cols-3">
          <GuestsStepper value={1} label="Guests, at the minimum" />
          <GuestsStepper value={2} label="Guests" />
          <GuestsStepper value={10} label="Guests, at the maximum" />
        </div>
      </Section>

      <Section id="price-range-input">
        <div className="grid max-w-3xl gap-6 sm:grid-cols-2">
          <PriceRangeInput idPrefix="pr-empty" />
          <PriceRangeInput idPrefix="pr-valid" min="1500" max="6000.50" />
          <PriceRangeInput idPrefix="pr-format" min="1,500" validateNow />
          <PriceRangeInput
            idPrefix="pr-order"
            min="6000"
            max="1500"
            validateNow
          />
        </div>
      </Section>

      <Section id="search-form">
        <SearchFormDemo />
      </Section>

      <Section id="search-summary">
        <div className="max-w-sm">
          <SearchSummary className="md:flex" initial={SEARCH_VALUES} />
        </div>
      </Section>

      <Section id="filters-panel">
        <div className="flex flex-wrap items-start gap-6">
          <Card className="w-[280px] p-4">
            <FiltersPanel idPrefix="design-filters" />
          </Card>
          <FiltersSheet className="lg:inline-flex" />
        </div>
      </Section>

      <Section id="hotel-card">
        <ul className="max-w-3xl space-y-3">
          {[
            searchResults.data[0],
            searchResults.data[1],
            searchResults.data[2],
          ].map((h) => (
            <li key={h.id}>
              <HotelCard hotel={h} nights={2} />
            </li>
          ))}
        </ul>
      </Section>

      <Section id="hotel-photo">
        <div className="flex flex-wrap gap-4">
          {(
            [
              ["With a photo", searchResults.data[0].photo],
              ["Without a photo", null],
              ["After a failed load", BROKEN_PHOTO],
            ] as const
          ).map(([label, photo]) => (
            <figure key={label} className="space-y-1.5">
              <HotelPhoto
                photo={photo}
                sizes="288px"
                className="aspect-[16/9] w-72 rounded-xl"
              />
              <figcaption className="text-muted-foreground text-xs">
                {label}
              </figcaption>
            </figure>
          ))}
        </div>
        <div className="mt-4 flex flex-wrap items-center gap-6">
          <PerkBadges freeCancellation breakfastIncluded />
          <PerkBadges freeCancellation breakfastIncluded muted />
        </div>
      </Section>

      <Section id="room-type-row">
        <Card className="max-w-3xl px-4">
          {hotelAvailable.data.roomTypes.map((r, i) => (
            <div key={r.id}>
              {i > 0 && <Separator />}
              <RoomTypeRow room={r} nights={2} />
            </div>
          ))}
          <Separator />
          <RoomTypeRow room={hotelNoDates.data.roomTypes[0]} nights={null} />
        </Card>
      </Section>

      <Section id="price-rating">
        <div className="flex flex-wrap items-center gap-6">
          <Price
            amount="6336.00"
            className="font-display text-xl font-extrabold tabular-nums"
          />
          <Price
            amount="6336.50"
            className="font-display text-xl font-extrabold tabular-nums"
          />
          <Price
            amount="1234567890.99"
            className="font-display text-xl font-extrabold tabular-nums"
          />
          <Rating value={8.6} />
          <Rating value={10} />
          <Rating value={0} />
          <Rating value={null} />
        </div>
      </Section>

      <Section id="states">
        <div className="grid max-w-3xl gap-4 sm:grid-cols-2">
          <EmptyState
            icon={SearchX}
            title="No hotels match"
            help="Try other dates, or loosen the price and star filters."
            action="Clear filters"
          />
          <ErrorState
            icon={ServerCrash}
            title="We couldn't load hotels"
            help="Something went wrong on our side. Your search is kept."
            action="Try again"
          />
        </div>
      </Section>
    </main>
  );
}
