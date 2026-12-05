import type { Metadata } from "next";
import { AlertCircle, Heart, Info, SlidersHorizontal, Star } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Sheet, SheetContent, SheetDescription, SheetTitle, SheetTrigger } from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { ToggleChip } from "@/components/ui/toggle";
import { CalendarDemo, PopoverDemo } from "./demos";

// The component gallery (spec 005 R4). Every section has an id, so
// /design#button links straight to it. Not for search engines.
export const metadata: Metadata = { title: "Design system · Roomlock", robots: { index: false } };

const TOKENS = [
  "background", "foreground", "card", "muted", "muted-foreground", "primary", "primary-foreground",
  "primary-subtle", "secondary", "accent", "urgency", "urgency-foreground", "destructive",
  "destructive-foreground", "border", "input", "ring", "photo",
];

const SECTIONS = [
  ["tokens", "Colour tokens"], ["type", "Type scale"], ["button", "Button"], ["badge", "Badge"],
  ["input", "Input and Label"], ["checkbox", "Checkbox"], ["toggle-chip", "ToggleChip"], ["select", "Select"],
  ["popover", "Popover"], ["calendar", "Calendar"], ["card", "Card and Separator"], ["skeleton", "Skeleton"],
  ["alert", "Alert"], ["sheet", "Sheet"],
] as const;

const title = Object.fromEntries(SECTIONS) as Record<(typeof SECTIONS)[number][0], string>;

function Section({ id, children }: { id: keyof typeof title; children: React.ReactNode }) {
  return (
    <section aria-labelledby={id} className="space-y-4 border-t py-8">
      <h2 id={id} className="text-lg font-semibold">
        <a href={`#${id}`} className="hover:underline">{title[id]}</a>
      </h2>
      {children}
    </section>
  );
}

export default function DesignPage() {
  return (
    <main className="mx-auto max-w-5xl px-4 py-8">
      <h1 className="text-3xl font-bold">Design system</h1>
      <p className="mt-2 max-w-prose text-muted-foreground">
        Harbour tokens and components from spec 005. Switch your OS to dark mode to see the dark theme.
      </p>
      <nav aria-label="Sections" className="mt-4 flex flex-wrap gap-x-4 gap-y-2 text-sm">
        {SECTIONS.map(([id, t]) => <a key={id} href={`#${id}`} className="text-primary underline-offset-4 hover:underline">{t}</a>)}
      </nav>

      <Section id="tokens">
        <ul className="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-6">
          {TOKENS.map((t) => (
            <li key={t} className="space-y-1.5">
              <div className="h-12 rounded-md border" style={{ background: `var(--${t})` }} />
              <code className="text-xs text-muted-foreground">--{t}</code>
            </li>
          ))}
        </ul>
      </Section>

      <Section id="type">
        <div className="space-y-3">
          <p className="font-display text-4xl font-extrabold tracking-tight">Riverside Teak House</p>
          <p className="font-display text-2xl font-bold">4 stays in Bangkok</p>
          <p className="font-display text-xl font-bold">Garden Double</p>
          <p>Breakfast is served on the river terrace every morning.</p>
          <p className="text-sm text-muted-foreground">Sleeps 2 · total, 2 nights</p>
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
          <Button size="icon" variant="outline" aria-label="Save to favourites"><Heart /></Button>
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
          <div className="grid gap-1.5"><Label htmlFor="in-default">City</Label><Input id="in-default" placeholder="Where are you going?" /></div>
          <div className="grid gap-1.5">
            <Label htmlFor="in-help">City</Label>
            <Input id="in-help" defaultValue="Bangkok" aria-describedby="in-help-text" />
            <p id="in-help-text" className="text-xs text-muted-foreground">The city name in English.</p>
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="in-invalid">Min price</Label>
            <Input id="in-invalid" defaultValue="1,500" aria-invalid="true" aria-describedby="in-invalid-text" />
            <p id="in-invalid-text" className="text-xs text-destructive">Enter an amount like 1500 or 1500.50</p>
          </div>
          <div className="grid gap-1.5"><Label htmlFor="in-disabled">Disabled</Label><Input id="in-disabled" disabled defaultValue="Chiang Mai" /></div>
        </div>
      </Section>

      <Section id="checkbox">
        <div className="flex flex-wrap items-center gap-6">
          <div className="flex items-center gap-2"><Checkbox id="cb-off" /><Label htmlFor="cb-off">Unchecked</Label></div>
          <div className="flex items-center gap-2"><Checkbox id="cb-on" defaultChecked /><Label htmlFor="cb-on">Checked</Label></div>
          <div className="flex items-center gap-2"><Checkbox id="cb-disabled" disabled /><Label htmlFor="cb-disabled">Disabled</Label></div>
        </div>
      </Section>

      <Section id="toggle-chip">
        <div className="flex flex-wrap gap-2" role="group" aria-label="Stars">
          <ToggleChip defaultPressed><Star aria-hidden />5 stars</ToggleChip>
          <ToggleChip><Star aria-hidden />4 stars</ToggleChip>
          <ToggleChip disabled><Star aria-hidden />3 stars</ToggleChip>
        </div>
      </Section>

      <Section id="select">
        <div className="grid max-w-md gap-1.5">
          <Label htmlFor="sort">Sort by</Label>
          <Select defaultValue="rating">
            <SelectTrigger id="sort"><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value="rating">Best rated</SelectItem>
              <SelectItem value="price_asc">Price, low to high</SelectItem>
              <SelectItem value="price_desc">Price, high to low</SelectItem>
            </SelectContent>
          </Select>
          <p className="text-xs text-muted-foreground">Open it to see the menu; it covers the page while open.</p>
        </div>
      </Section>

      <Section id="popover"><PopoverDemo /></Section>

      <Section id="calendar">
        <p className="text-sm text-muted-foreground">A range from 15 to 17 January 2027; days before 5 January are disabled.</p>
        <CalendarDemo />
      </Section>

      <Section id="card">
        <Card className="max-w-md p-5">
          <p className="font-display text-lg font-bold">Riverside Teak House</p>
          <p className="text-sm text-muted-foreground">Bangkok · 4 stars</p>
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
          <Alert><Info aria-hidden /><AlertTitle>Prices are totals</AlertTitle><AlertDescription>Every price is for the whole stay.</AlertDescription></Alert>
          <Alert variant="destructive"><AlertCircle aria-hidden /><AlertTitle>Search failed</AlertTitle><AlertDescription>Something went wrong on our side. Try again.</AlertDescription></Alert>
        </div>
      </Section>

      <Section id="sheet">
        <Sheet>
          <SheetTrigger asChild><Button variant="outline"><SlidersHorizontal aria-hidden />Filters</Button></SheetTrigger>
          <SheetContent>
            <SheetTitle className="font-display text-lg font-bold">Filters</SheetTitle>
            <SheetDescription className="mt-1 text-sm text-muted-foreground">On phones, filters open from the bottom.</SheetDescription>
            <div className="mt-4 flex flex-wrap gap-2" role="group" aria-label="Stars">
              <ToggleChip>5 stars</ToggleChip><ToggleChip>4 stars</ToggleChip>
            </div>
          </SheetContent>
        </Sheet>
      </Section>
    </main>
  );
}
