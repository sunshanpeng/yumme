import { formatRelativeTime } from "../lib/format";
import { formatTime } from "../lib/platform";
import { cn } from "../lib/utils";
import { Tooltip, TooltipContent, TooltipTrigger } from "./ui/tooltip";

export function RelativeTime({
  value,
  fallback = "—",
  prefix,
  className,
}: {
  value?: string;
  fallback?: string;
  prefix?: string;
  className?: string;
}) {
  if (!value || !Number.isFinite(Date.parse(value))) {
    return <span className={cn("tabular-nums text-muted-foreground", className)}>{fallback}</span>;
  }
  const exact = formatTime(value);
  const rel = formatRelativeTime(value);
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <time dateTime={value} className={cn("whitespace-nowrap tabular-nums", className)}>
          {prefix ? `${prefix}${rel}` : rel}
        </time>
      </TooltipTrigger>
      <TooltipContent className="tabular-nums">{exact}</TooltipContent>
    </Tooltip>
  );
}
