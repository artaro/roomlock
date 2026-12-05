import { cn } from "@/lib/utils";
export function Card({ className, ...props }: React.ComponentProps<"div">) {
  return <div data-slot="card" className={cn("rounded-xl bg-card text-card-foreground shadow-raised", className)} {...props} />;
}
