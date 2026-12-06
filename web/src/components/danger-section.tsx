import type { ReactNode } from "react";
import { AlertTriangle } from "lucide-react";

export function DangerSection({
  title,
  description,
  children,
}: {
  title: string;
  description: string;
  children: ReactNode;
}) {
  return (
    <section className="section-danger space-y-4">
      <div className="flex items-start gap-3">
        <span className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-md border border-danger-border bg-danger-surface text-destructive">
          <AlertTriangle className="size-4" aria-hidden="true" />
        </span>
        <div className="min-w-0">
          <h2 className="section-title text-destructive">{title}</h2>
          <p className="mt-1 text-sm text-muted-foreground">{description}</p>
        </div>
      </div>
      <div className="border-t border-danger-border/60 pt-4">{children}</div>
    </section>
  );
}
