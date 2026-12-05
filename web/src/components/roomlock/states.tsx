import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";

import { Button } from "@/components/ui/button";
/** `action` is a label for a plain button (the mockups), or a node: a link or a button with a handler (006). */
/** `level` 1 when the state is the whole page, as on "Hotel not found". */
export function EmptyState({
  icon: Icon,
  title,
  help,
  action,
  children,
  level = 2,
}: {
  icon: LucideIcon;
  title: string;
  help: string;
  action?: string | ReactNode;
  children?: ReactNode;
  level?: 1 | 2;
}) {
  const Heading = level === 1 ? "h1" : "h2";
  return (
    <div className="flex flex-col items-center gap-3 rounded-xl border border-dashed px-6 py-12 text-center">
      <Icon className="text-muted-foreground size-8" aria-hidden />
      <Heading className="text-lg font-semibold">{title}</Heading>
      <p className="text-muted-foreground max-w-sm text-sm">{help}</p>
      {typeof action === "string" ? (
        <Button variant="outline">{action}</Button>
      ) : (
        action
      )}
      {children}
    </div>
  );
}
export function ErrorState({
  icon: Icon,
  title,
  help,
  action,
}: {
  icon: LucideIcon;
  title: string;
  help: string;
  action: string | ReactNode;
}) {
  return (
    <div
      role="alert"
      className="flex flex-col items-center gap-3 rounded-xl border px-6 py-12 text-center"
    >
      <Icon className="text-destructive size-8" aria-hidden />
      <h2 className="text-lg font-semibold">{title}</h2>
      <p className="text-muted-foreground max-w-sm text-sm">{help}</p>
      {typeof action === "string" ? <Button>{action}</Button> : action}
    </div>
  );
}
