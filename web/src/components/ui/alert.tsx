import { cn } from "@/lib/utils";
export function Alert({
  className,
  variant = "default",
  ...props
}: React.ComponentProps<"div"> & { variant?: "default" | "destructive" }) {
  return (
    <div
      role="alert"
      data-slot="alert"
      className={cn(
        "relative grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 rounded-lg border px-4 py-3 text-sm [&>svg]:size-4 [&>svg]:translate-y-0.5",
        variant === "destructive"
          ? "border-destructive bg-card text-destructive"
          : "bg-card text-card-foreground",
        className
      )}
      {...props}
    />
  );
}
export function AlertTitle({
  className,
  ...props
}: React.ComponentProps<"div">) {
  return (
    <div className={cn("col-start-2 font-medium", className)} {...props} />
  );
}
export function AlertDescription({
  className,
  ...props
}: React.ComponentProps<"div">) {
  return (
    <div
      className={cn("text-muted-foreground col-start-2", className)}
      {...props}
    />
  );
}
