import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";
import { Button } from "@/components/ui/button";
/** `action` is a label for a plain button (the mockups), or a node: a link or a button with a handler (006). */
export function EmptyState({ icon: Icon, title, help, action, children }: { icon: LucideIcon; title: string; help: string; action?: string | ReactNode; children?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-3 rounded-xl border border-dashed px-6 py-12 text-center">
      <Icon className="size-8 text-muted-foreground" aria-hidden />
      <h2 className="text-lg font-semibold">{title}</h2>
      <p className="max-w-sm text-sm text-muted-foreground">{help}</p>
      {typeof action === "string" ? <Button variant="outline">{action}</Button> : action}
      {children}
    </div>
  );
}
export function ErrorState({ icon: Icon, title, help, action }: { icon: LucideIcon; title: string; help: string; action: string | ReactNode }) {
  return (
    <div role="alert" className="flex flex-col items-center gap-3 rounded-xl border px-6 py-12 text-center">
      <Icon className="size-8 text-destructive" aria-hidden />
      <h2 className="text-lg font-semibold">{title}</h2>
      <p className="max-w-sm text-sm text-muted-foreground">{help}</p>
      {typeof action === "string" ? <Button>{action}</Button> : action}
    </div>
  );
}
