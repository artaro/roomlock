"use client";
import { ChevronLeft, ChevronRight } from "lucide-react";
import { DayPicker, type DayPickerProps } from "react-day-picker";

import { dayLabel } from "@/lib/dates";
import { cn } from "@/lib/utils";

import { buttonVariants } from "./button";
export function Calendar({ className, classNames, ...props }: DayPickerProps) {
  return (
    <DayPicker
      showOutsideDays={false}
      labels={{ labelDayButton: (d, m) => dayLabel(d, Boolean(m.selected)) }}
      className={cn("p-1", className)}
      classNames={{
        months: "relative flex flex-col gap-4 sm:flex-row",
        month: "flex flex-col gap-3",
        month_caption:
          "flex h-9 items-center justify-center text-sm font-medium",
        nav: "absolute inset-x-0 top-0 flex items-center justify-between",
        button_previous: cn(
          buttonVariants({ variant: "ghost", size: "icon" }),
          "size-9"
        ),
        button_next: cn(
          buttonVariants({ variant: "ghost", size: "icon" }),
          "size-9"
        ),
        month_grid: "border-collapse",
        weekdays: "flex",
        weekday: "w-10 text-center text-xs font-normal text-muted-foreground",
        week: "mt-1 flex",
        day: "relative size-10 p-0 text-center text-sm",
        day_button:
          "size-10 rounded-md outline-none hover:bg-accent focus-visible:ring-[3px] focus-visible:ring-ring disabled:pointer-events-none",
        range_start:
          "rounded-l-md bg-primary-subtle [&>button]:bg-primary [&>button]:text-primary-foreground",
        range_end:
          "rounded-r-md bg-primary-subtle [&>button]:bg-primary [&>button]:text-primary-foreground",
        range_middle:
          "bg-primary-subtle text-foreground [&>button]:rounded-none",
        selected: "",
        today: "font-semibold underline underline-offset-4",
        disabled: "text-muted-foreground opacity-50",
        outside: "text-muted-foreground",
        hidden: "invisible",
        ...classNames,
      }}
      components={{
        Chevron: ({ orientation }) =>
          orientation === "left" ? (
            <ChevronLeft className="size-4" />
          ) : (
            <ChevronRight className="size-4" />
          ),
      }}
      {...props}
    />
  );
}
