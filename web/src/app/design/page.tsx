import type { Metadata } from "next";
import { AlertCircle, Heart, Info } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Checkbox } from "@/components/ui/checkbox";
import { ToggleChip } from "@/components/ui/toggle";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Skeleton } from "@/components/ui/skeleton";
import { Card } from "@/components/ui/card";
import { SiteHeader } from "@/components/roomlock/site-header";
import { DateRangePicker } from "@/components/roomlock/date-range-picker";
import { GuestsStepper } from "@/components/roomlock/guests-stepper";
import { PriceRangeInput } from "@/components/roomlock/price-range-input";
import { HotelCard } from "@/components/roomlock/hotel-card";
import { RoomTypeRow } from "@/components/roomlock/room-type-row";
import { EARLIEST, RANGE } from "@/components/roomlock/search-form";
import { searchResults } from "@/fixtures/search";
import { hotelAvailable } from "@/fixtures/hotel";

export const metadata: Metadata = { title: "Design system · Roomlock", robots: { index: false } };

const TOKENS = ["background", "foreground", "card", "muted", "muted-foreground", "primary", "primary-foreground", "primary-subtle", "secondary", "urgency", "urgency-foreground", "destructive", "border", "input", "ring", "photo"];

function Section({ id, title, children }: { id: string; title: string; children: React.ReactNode }) {
  return (
    <section id={id} className="space-y-4 border-t py-8">
      <h2 className="text-lg font-semibold"><a href={`#${id}`} className="hover:underline">{title}</a></h2>
      {children}
    </section>
  );
}

export default function DesignPage() {
  return (
    <>
      <SiteHeader />
      <main className="mx-auto max-w-5xl px-4 py-8">
        <h1 className="text-3xl font-semibold tracking-tight">Design system</h1>
        <p className="mt-2 max-w-prose text-muted-foreground">Tokens and components from spec 005. Change the OS theme to see dark mode.</p>

        <Section id="tokens" title="Colour tokens">
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-5">
            {TOKENS.map((t) => (
              <div key={t} className="space-y-1.5">
                <div className="h-12 rounded-md border" style={{ background: `var(--${t})` }} />
                <code className="text-xs text-muted-foreground">--{t}</code>
              </div>
            ))}
          </div>
        </Section>

        <Section id="type" title="Type scale">
          <div className="space-y-2">
            <p className="font-display text-4xl font-extrabold tracking-tight">Riverside Teak House <span className="text-sm font-normal text-muted-foreground">3xl / page title</span></p>
            <p className="font-display text-[28px] font-bold">4 hotels in Bangkok <span className="text-sm font-normal text-muted-foreground">xl / section</span></p>
            <p className="font-display text-xl font-bold">Garden Double <span className="text-sm font-normal text-muted-foreground">lg / card title</span></p>
            <p>Breakfast is served on the river terrace. <span className="text-sm text-muted-foreground">base / body</span></p>
            <p className="text-sm text-muted-foreground">Sleeps 2 · total for 2 nights <span>sm / meta</span></p>
          </div>
        </Section>

        <Section id="button" title="Button">
          <div className="flex flex-wrap items-center gap-3">
            <Button>Default</Button><Button variant="secondary">Secondary</Button><Button variant="outline">Outline</Button>
            <Button variant="ghost">Ghost</Button><Button variant="destructive">Destructive</Button><Button variant="link">Link</Button>
          </div>
          <div className="flex flex-wrap items-center gap-3">
            <Button size="sm">Small</Button><Button>Default</Button><Button size="lg">Large</Button>
            <Button size="icon" variant="outline" aria-label="Save"><Heart /></Button>
            <Button disabled>Disabled</Button><Button loading>Reserving</Button>
          </div>
        </Section>

        <Section id="badge" title="Badge">
          <div className="flex flex-wrap gap-3"><Badge>Default</Badge><Badge variant="secondary">Secondary</Badge><Badge variant="urgency">Only 2 left</Badge><Badge variant="outline">New</Badge></div>
        </Section>

        <Section id="input" title="Input, Label, Checkbox">
          <div className="grid gap-6 sm:grid-cols-2">
            <div className="grid gap-1.5"><Label htmlFor="d1">City</Label><Input id="d1" placeholder="Where are you going?" /></div>
            <div className="grid gap-1.5"><Label htmlFor="d2">City</Label><Input id="d2" defaultValue="Bangkok" aria-describedby="d2-h" /><p id="d2-h" className="text-xs text-muted-foreground">City name in English.</p></div>
            <div className="grid gap-1.5"><Label htmlFor="d3">Disabled</Label><Input id="d3" disabled defaultValue="Chiang Mai" /></div>
            <div className="flex items-center gap-6 pt-6">
              <div className="flex items-center gap-2"><Checkbox id="c1" /><Label htmlFor="c1">Unchecked</Label></div>
              <div className="flex items-center gap-2"><Checkbox id="c2" defaultChecked /><Label htmlFor="c2">Checked</Label></div>
              <div className="flex items-center gap-2"><Checkbox id="c3" disabled /><Label htmlFor="c3">Disabled</Label></div>
            </div>
          </div>
        </Section>

        <Section id="toggle-chip" title="ToggleChip">
          <div className="flex flex-wrap gap-2"><ToggleChip defaultPressed>5 stars</ToggleChip><ToggleChip>4 stars</ToggleChip><ToggleChip disabled>3 stars</ToggleChip></div>
        </Section>

        <Section id="date-range-picker" title="DateRangePicker">
          <div className="grid gap-4 sm:grid-cols-3">
            <div className="grid gap-1.5"><Label htmlFor="drp1">Empty</Label><DateRangePicker id="drp1" earliest={EARLIEST} /></div>
            <div className="grid gap-1.5"><Label htmlFor="drp2">Check-in only</Label><DateRangePicker id="drp2" earliest={EARLIEST} value={{ from: RANGE.from }} /></div>
            <div className="grid gap-1.5"><Label htmlFor="drp3">Full range</Label><DateRangePicker id="drp3" earliest={EARLIEST} value={RANGE} /></div>
          </div>
        </Section>

        <Section id="guests-stepper" title="GuestsStepper">
          <div className="grid max-w-2xl gap-4 sm:grid-cols-3">
            {[1, 2, 10].map((v) => <div key={v} className="grid gap-1.5"><span id={`g${v}`} className="text-sm font-medium">At {v}</span><GuestsStepper value={v} labelId={`g${v}`} /></div>)}
          </div>
        </Section>

        <Section id="price-range-input" title="PriceRangeInput">
          <div className="grid gap-6 sm:grid-cols-3">
            <PriceRangeInput idPrefix="p1" />
            <PriceRangeInput idPrefix="p2" min="1500." validateNow />
            <PriceRangeInput idPrefix="p3" min="5000" max="2000" validateNow />
          </div>
        </Section>

        <Section id="hotel-card" title="HotelCard">
          <div className="space-y-3">{searchResults.data.slice(0, 3).map((h) => <HotelCard key={h.id} hotel={h} nights={2} />)}</div>
        </Section>

        <Section id="room-type-row" title="RoomTypeRow">
          <Card className="divide-y px-4">
            {hotelAvailable.roomTypes.map((r) => <RoomTypeRow key={r.id} room={r} nights={2} />)}
            <RoomTypeRow room={{ ...hotelAvailable.roomTypes[0], availability: null }} nights={null} />
          </Card>
        </Section>

        <Section id="alert" title="Alert and Skeleton">
          <Alert><Info /><AlertTitle>Prices are totals</AlertTitle><AlertDescription>Every price includes taxes for the whole stay.</AlertDescription></Alert>
          <Alert variant="destructive"><AlertCircle /><AlertTitle>Payment failed</AlertTitle><AlertDescription>Your card was declined. Try another card.</AlertDescription></Alert>
          <div className="space-y-2"><Skeleton className="h-4 w-64" /><Skeleton className="h-24 w-full" /></div>
        </Section>
      </main>
    </>
  );
}
