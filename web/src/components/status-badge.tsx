import { HelpCircle } from "lucide-react";
import type { StatusMeta, StatusTone } from "../lib/status";
import { cn } from "../lib/utils";
import { Tooltip, TooltipContent, TooltipTrigger } from "./ui/tooltip";

const toneStyles: Record<StatusTone, { pill: string; dot: string }> = {
  success: {
    pill: "border-success-border bg-success-surface text-success",
    dot: "bg-success",
  },
  info: {
    pill: "border-info-border bg-info-surface text-info",
    dot: "bg-info",
  },
  warning: {
    pill: "border-warning-border bg-warning-surface text-warning",
    dot: "bg-warning",
  },
  danger: {
    pill: "border-danger-border bg-danger-surface text-destructive",
    dot: "bg-destructive",
  },
  neutral: {
    pill: "border-border bg-surface-subtle text-muted-foreground",
    dot: "bg-muted-foreground/60",
  },
};

export function StatusBadge({
  label,
  tone,
  pulse = false,
  tooltip,
  className,
}: {
  label: string;
  tone: StatusTone;
  pulse?: boolean;
  tooltip?: string;
  className?: string;
}) {
  const style = toneStyles[tone];
  const content = (
    <span
      className={cn(
        "inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border px-2.5 py-0.5 text-xs font-medium leading-4",
        style.pill,
        className,
      )}
    >
      <span
        aria-hidden="true"
        className={cn(
          "size-1.5 shrink-0 rounded-full",
          style.dot,
          pulse && "motion-safe:animate-pulse",
        )}
      />
      <span>{label}</span>
    </span>
  );
  if (!tooltip) return content;
  return (
    <Tooltip>
      <TooltipTrigger asChild>{content}</TooltipTrigger>
      <TooltipContent>{tooltip}</TooltipContent>
    </Tooltip>
  );
}

export function StatusFromMeta({
  meta,
  tooltip,
  className,
}: {
  meta: StatusMeta;
  tooltip?: string;
  className?: string;
}) {
  return <StatusBadge label={meta.label} tone={meta.tone} pulse={meta.pulse} tooltip={tooltip} className={className} />;
}

export function HelpTip({ content, label = "查看说明" }: { content: string; label?: string }) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <button
          type="button"
          aria-label={label}
          className="inline-flex size-5 items-center justify-center rounded-full text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
        >
          <HelpCircle className="size-3.5" aria-hidden="true" />
        </button>
      </TooltipTrigger>
      <TooltipContent>{content}</TooltipContent>
    </Tooltip>
  );
}
