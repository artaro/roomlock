"use client";
import { CalendarDays } from "lucide-react";
import dynamic from "next/dynamic";
import { useId, useState } from "react";

import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import { Skeleton } from "@/components/ui/skeleton";
import {
  earliestCheckInHere,
  isDayDisabled,
  pickDay,
  type Range,
  rangeLabel,
} from "@/lib/dates";
import { cn } from "@/lib/utils";

// Loaded only when the picker first opens, so react-day-picker stays out of
// the page's First Load JS (005 R5g, R16). The skeleton has the calendar's size.
const Calendar = dynamic(
  () => import("@/components/ui/calendar").then((m) => m.Calendar),
  {
    ssr: false,
    loading: () => <Skeleton className="h-[318px] w-[284px]" aria-hidden />,
  }
);

type Props = {
  value?: Range;
  onChange?: (r: Range) => void;
  /** Defaults to the browser's earliest check-in (R5a); /design passes a fixed day. */
  earliest?: Date;
  id?: string;
  className?: string;
  /** The visible label's id: the trigger is named "<label> <range>", so its name contains its text. */
  labelId: string;
  /** Marks the trigger invalid and links its error message (006 R7, R19). */
  errorId?: string;
};

export function DateRangePicker({
  value,
  onChange,
  earliest: fixedEarliest,
  id,
  className,
  labelId,
  errorId,
}: Props) {
  const valueId = useId();
  const [range, setRange] = useState<Range | undefined>(value);
  // Computed in the browser on first open: the calendar never renders on the server.
  const [earliest, setEarliest] = useState<Date | undefined>(fixedEarliest);
  const [open, setOpen] = useState(false);

  const onOpenChange = (next: boolean) => {
    if (next && !earliest) setEarliest(earliestCheckInHere());
    setOpen(next);
  };
  const choose = (day: Date) => {
    const next = pickDay(range, day);
    setRange(next);
    onChange?.(next);
  };

  return (
    <Popover open={open} onOpenChange={onOpenChange}>
      <PopoverTrigger
        id={id}
        aria-labelledby={`${labelId} ${valueId}`}
        aria-invalid={errorId ? true : undefined}
        aria-describedby={errorId}
        className={cn(
          "border-input bg-card focus-visible:ring-ring flex h-11 w-full items-center gap-2 rounded-md border px-3 text-left text-[15px] outline-none focus-visible:ring-[3px]",
          !range?.from && "text-muted-foreground",
          className
        )}
      >
        <CalendarDays
          className="text-muted-foreground size-4 shrink-0"
          aria-hidden
        />
        <span id={valueId} className="truncate">
          {rangeLabel(range?.from, range?.to)}
        </span>
      </PopoverTrigger>
      {/* Focus stays on the trigger while the calendar loads; its autoFocus then focuses a day (R13a). */}
      <PopoverContent
        className="w-auto"
        onOpenAutoFocus={(e) => e.preventDefault()}
      >
        {earliest && (
          <Calendar
            mode="range"
            autoFocus
            numberOfMonths={1}
            defaultMonth={range?.from ?? earliest}
            selected={
              range?.from ? { from: range.from, to: range.to } : undefined
            }
            disabled={(day: Date) => isDayDisabled(day, range, earliest)}
            onDayClick={choose}
          />
        )}
        <p className="text-muted-foreground mt-2 px-1 text-xs">
          Stays of 1 to 30 nights.
        </p>
      </PopoverContent>
    </Popover>
  );
}
