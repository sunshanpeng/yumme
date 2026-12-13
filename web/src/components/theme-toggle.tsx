import { Monitor, Moon, Sun, type LucideIcon } from "lucide-react";
import { useTheme, type ThemePref } from "../lib/theme";
import { cn } from "../lib/utils";
import { Button } from "./ui/button";

const PREF_META: Record<ThemePref, { label: string; Icon: LucideIcon }> = {
  dark: { label: "深色", Icon: Moon },
  light: { label: "浅色", Icon: Sun },
  auto: { label: "跟随系统", Icon: Monitor },
};

/**
 * Three-state theme cycle button (dark -> light -> auto). Reads the shared
 * theme store so it stays in sync with `theme-init.js` and other toggles.
 * `size-8!` is important on purpose: `size="icon"` emits `h-9 w-9`, and plain
 * `size-8` loses the Tailwind cascade (numeric utilities sort ascending), so
 * the explicit win keeps the button at the topbar's 32px action height.
 */
export function ThemeToggle({ className }: { className?: string }) {
  const { pref, cycle } = useTheme();
  const { label, Icon } = PREF_META[pref];
  const title = `切换主题（当前：${label}）`;
  return (
    <Button
      type="button"
      variant="outline"
      size="icon"
      className={cn("size-8!", className)}
      aria-label={title}
      title={title}
      onClick={cycle}
    >
      <Icon className="size-3.5" aria-hidden="true" />
    </Button>
  );
}
