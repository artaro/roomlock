import type { LucideIcon } from "lucide-react";
import { Button } from "@/components/ui/button";
export function EmptyState({ icon: Icon, title, help, action }: { icon: LucideIcon; title: string; help: string; action: string }) {
  return (
    <div className="flex flex-col items-center gap-3 rounded-xl border border-dashed px-6 py-12 text-center">
      <Icon className="size-8 text-muted-foreground" aria-hidden />
      <h2 className="text-lg font-semibold">{title}</h2>
      <p className="max-w-sm text-sm text-muted-foreground">{help}</p>
      <Button variant="outline">{action}</Button>
    </div>
  );
}
export function ErrorState({ icon: Icon, title, help, action }: { icon: LucideIcon; title: string; help: string; action: string }) {
  return (
    <div role="alert" className="flex flex-col items-center gap-3 rounded-xl border px-6 py-12 text-center">
      <Icon className="size-8 text-destructive" aria-hidden />
      <h2 className="text-lg font-semibold">{title}</h2>
      <p className="max-w-sm text-sm text-muted-foreground">{help}</p>
      <Button>{action}</Button>
    </div>
  );
}
