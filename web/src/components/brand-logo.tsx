import { cn } from "../lib/utils";

/** Icon size in px for each brand size variant. */
const ICON_SIZES: Record<"sm" | "md", number> = {
  sm: 24,
  md: 30,
};

/**
 * Shared brand lockup: the Y-node topology mark ported from the yumme-website
 * navbar plus a monospace "Yumme" wordmark. Colors ride semantic tokens
 * (`--color-background` / `--color-primary` / ...) so the mark adapts to the
 * active dark / light theme without extra wiring.
 */
export function BrandLogo({
  size = "sm",
  showWordmark = true,
  className,
}: {
  size?: "sm" | "md";
  showWordmark?: boolean;
  className?: string;
}) {
  const iconSize = ICON_SIZES[size];
  return (
    <span className={cn("inline-flex items-center gap-2", className)}>
      <svg
        width={iconSize}
        height={iconSize}
        viewBox="0 0 32 32"
        fill="none"
        aria-hidden="true"
        className="shrink-0"
      >
        <rect width="32" height="32" rx="7" className="fill-background stroke-brand-border" strokeWidth="1.5" />
        <path
          d="M8.5 9.5L16 16.5L23.5 9.5"
          className="stroke-primary"
          strokeWidth="2.5"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
        <path d="M16 16.5V23.5" className="stroke-primary" strokeWidth="2.5" strokeLinecap="round" />
        <circle cx="8.5" cy="9.5" r="2" className="fill-primary" />
        <circle cx="23.5" cy="9.5" r="2" className="fill-primary" />
        <circle cx="16" cy="23.5" r="2" className="fill-foreground" />
      </svg>
      {showWordmark && (
        <span
          className={cn(
            "font-mono font-semibold tracking-tight text-foreground",
            size === "md" ? "text-xl" : "text-sm",
          )}
        >
          Yumme
        </span>
      )}
    </span>
  );
}
