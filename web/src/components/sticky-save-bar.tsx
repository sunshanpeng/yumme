import type { ReactNode } from "react";

export function StickySaveBar({
  visible,
  message = "有未保存的更改",
  hint,
  children,
}: {
  visible: boolean;
  message?: string;
  hint?: string;
  children: ReactNode;
}) {
  if (!visible) return null;
  return (
    <div
      role="region"
      aria-label="未保存更改操作栏"
      className="sticky bottom-4 z-20 mt-6 rounded-xl border border-border-strong bg-card/95 px-4 py-3 shadow-lg backdrop-blur sm:px-5"
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 items-center gap-2.5">
          <span aria-hidden="true" className="size-2 shrink-0 rounded-full bg-warning" />
          <div className="min-w-0">
            <p className="text-sm font-medium">{message}</p>
            {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2">{children}</div>
      </div>
    </div>
  );
}
