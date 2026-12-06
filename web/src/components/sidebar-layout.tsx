import type { ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import type { LucideIcon } from "lucide-react";
import { cn } from "../lib/utils";

export type SidebarNavItem = {
  to: string;
  params?: Record<string, string>;
  label: string;
  icon?: LucideIcon;
  active?: boolean;
  exact?: boolean;
};

export type SidebarNavGroup = {
  title?: string;
  items: SidebarNavItem[];
};

// 桌面端 208px 左侧分组侧栏 + 移动端自动换行分段导航；统一服务全局管理、空间管理、应用设置与个人账户。
export function SidebarLayout({
  groups,
  navLabel,
  children,
  header,
}: {
  groups: SidebarNavGroup[];
  navLabel: string;
  children: ReactNode;
  header?: ReactNode;
}) {
  const flatItems = groups.flatMap((group) => group.items);
  return (
    <div className="page">
      {header}
      <nav aria-label={`${navLabel}（移动导航）`} className="mb-5 lg:hidden">
        <div className="segmented-nav flex w-full">
          {flatItems.map((item) => {
            const Icon = item.icon;
            return (
              <Link
                key={item.to}
                to={item.to as never}
                params={item.params as never}
                activeOptions={item.exact ? { exact: true } : undefined}
                aria-current={item.active ? "page" : undefined}
              >
                {Icon && <Icon className="size-3.5 shrink-0" aria-hidden="true" />}
                <span>{item.label}</span>
              </Link>
            );
          })}
        </div>
      </nav>
      <div className="grid items-start gap-6 lg:grid-cols-[208px_minmax(0,1fr)] lg:gap-8">
        <aside className="hidden lg:sticky lg:top-20 lg:block">
          <nav aria-label={navLabel} className="space-y-5">
            {groups.map((group, index) => (
              <div key={group.title ?? index} className="space-y-1">
                {group.title && (
                  <p className="px-2.5 pb-1 text-[11px] font-semibold tracking-wider text-muted-foreground">
                    {group.title}
                  </p>
                )}
                {group.items.map((item) => {
                  const Icon = item.icon;
                  return (
                    <Link
                      key={item.to}
                      to={item.to as never}
                      params={item.params as never}
                      activeOptions={item.exact ? { exact: true } : undefined}
                      aria-current={item.active ? "page" : undefined}
                      className={cn(
                        "flex items-center gap-2.5 rounded-md px-2.5 py-2 text-sm font-medium transition-colors",
                        item.active
                          ? "bg-accent text-foreground"
                          : "text-muted-foreground hover:bg-accent/60 hover:text-foreground",
                      )}
                    >
                      {Icon && <Icon className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />}
                      <span className="truncate">{item.label}</span>
                    </Link>
                  );
                })}
              </div>
            ))}
          </nav>
        </aside>
        <div className="min-w-0">{children}</div>
      </div>
    </div>
  );
}
