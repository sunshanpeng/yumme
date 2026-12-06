import type { ReactNode } from "react";
import { Lock, Plus, Trash2 } from "lucide-react";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { Input } from "./ui/input";

export type KVItem = {
  key: string;
  name: string;
  value: string;
  sensitive?: boolean;
  keepExisting?: boolean;
};

// 高密度表格化键值对编辑器：同时复用于运行环境变量与构建参数。
export function KVEditor({
  items,
  onChange,
  readOnly = false,
  allowSensitive = false,
  maxItems = 200,
  addLabel = "添加项",
  emptyText = "尚未添加任何项。",
  namePlaceholder = "KEY_NAME",
  valuePlaceholder = "输入值",
  headerActions,
  dataEditAttr = false,
}: {
  items: KVItem[];
  onChange: (next: KVItem[]) => void;
  readOnly?: boolean;
  allowSensitive?: boolean;
  maxItems?: number;
  addLabel?: string;
  emptyText?: string;
  namePlaceholder?: string;
  valuePlaceholder?: string;
  headerActions?: ReactNode;
  dataEditAttr?: boolean;
}) {
  const editProps = dataEditAttr ? { "data-config-edit": "" } : {};
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-end gap-2">
        {headerActions}
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={readOnly || items.length >= maxItems}
          {...editProps}
          onClick={() =>
            onChange([
              ...items,
              { key: crypto.randomUUID(), name: "", value: "", sensitive: false, keepExisting: false },
            ])
          }
        >
          <Plus />
          {addLabel}
        </Button>
      </div>
      {items.length === 0 ? (
        <div className="rounded-md border border-dashed bg-surface-subtle/40 px-4 py-6 text-center text-sm text-muted-foreground">
          {emptyText}
        </div>
      ) : (
        <div className="overflow-hidden rounded-lg border bg-card">
          <div className="hidden grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)_auto] gap-3 border-b bg-surface-subtle/70 px-3 py-2 text-xs font-medium text-muted-foreground sm:grid">
            <span>名称</span>
            <span>值</span>
            <span className="text-right">操作</span>
          </div>
          <div className="divide-y">
            {items.map((item, index) => (
              <div
                key={item.key}
                className="grid gap-2.5 p-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)_auto] sm:items-center sm:gap-3"
              >
                <Input
                  aria-label={`第 ${index + 1} 项名称`}
                  value={item.name}
                  disabled={readOnly || item.keepExisting}
                  placeholder={namePlaceholder}
                  autoComplete="off"
                  spellCheck={false}
                  className="font-mono text-xs"
                  onChange={(event) =>
                    onChange(items.map((v) => (v.key === item.key ? { ...v, name: event.target.value } : v)))
                  }
                />
                <div className="flex min-w-0 items-center gap-2">
                  <Input
                    aria-label={`第 ${index + 1} 项值`}
                    value={item.keepExisting ? "" : item.value}
                    type={item.sensitive ? "password" : "text"}
                    disabled={readOnly || item.keepExisting}
                    placeholder={item.keepExisting ? "已加密保存（保留原值）" : valuePlaceholder}
                    autoComplete="off"
                    className="min-w-0 flex-1 font-mono text-xs"
                    onChange={(event) =>
                      onChange(items.map((v) => (v.key === item.key ? { ...v, value: event.target.value } : v)))
                    }
                  />
                  {item.keepExisting && !readOnly && (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="shrink-0"
                      {...editProps}
                      onClick={() =>
                        onChange(
                          items.map((v) =>
                            v.key === item.key ? { ...v, keepExisting: false, value: "" } : v,
                          ),
                        )
                      }
                    >
                      替换
                    </Button>
                  )}
                </div>
                <div className="flex items-center justify-between gap-2 sm:justify-end">
                  {allowSensitive && (
                    <label
                      className={`inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-md border px-2.5 text-xs transition-colors ${
                        item.sensitive
                          ? "border-primary/35 bg-accent/60 font-medium text-foreground"
                          : "bg-surface-subtle/60 text-muted-foreground hover:border-border-strong"
                      }`}
                    >
                      <Checkbox
                        disabled={readOnly || item.keepExisting}
                        checked={!!item.sensitive}
                        onChange={(event) =>
                          onChange(
                            items.map((v) =>
                              v.key === item.key ? { ...v, sensitive: event.target.checked } : v,
                            ),
                          )
                        }
                      />
                      <Lock className="size-3" aria-hidden="true" />
                      敏感
                    </label>
                  )}
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    className="size-8 text-muted-foreground hover:text-destructive"
                    aria-label={`移除第 ${index + 1} 项`}
                    disabled={readOnly}
                    {...editProps}
                    onClick={() => onChange(items.filter((v) => v.key !== item.key))}
                  >
                    <Trash2 className="size-4" />
                  </Button>
                </div>
              </div>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}
