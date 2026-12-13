import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Activity, Copy, RefreshCw, ScrollText, Search } from "lucide-react";
import { toast } from "sonner";
import { InventoryService, type SystemComponent } from "../gen/platform/v1/inventory_pb";
import { sessionOptions } from "../session";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../components/ui/select";
import { Switch } from "../components/ui/switch";
import { DataTable, Empty, Notice, QueryState } from "../components/console-kit";
import { RelativeTime } from "../components/relative-time";
import { TableSkeleton } from "../components/skeletons";
import { StatusBadge } from "../components/status-badge";
import type { StatusTone } from "../lib/status";
import { useRPC } from "../lib/queries";

const COMPONENT_ROLES: Record<string, string> = {
  "yumme-server": "控制面与 Web 控制台",
  "yumme-worker": "集群级执行内核（0 PVC）",
  "yumme-postgres": "PostgreSQL 业务数据库",
  "yumme-redis": "Redis 会话与频控缓存",
  "yumme-rustfs": "RustFS 对象存储（S3）",
  "yumme-registry": "内置轻量私有镜像仓库",
  "yumme-buildkit": "无状态 rootless BuildKit",
  traefik: "Traefik 入口与 ACME HTTPS 网关",
  "yumme-server-bootstrap": "数据库迁移与管理员初始化任务",
  "yumme-rustfs-init": "对象存储桶初始化任务",
};

function shortImageTag(image: string): string {
  if (!image) return "—";
  const withoutDigest = image.split("@")[0] ?? image;
  const lastSlash = withoutDigest.lastIndexOf("/");
  return lastSlash >= 0 ? withoutDigest.slice(lastSlash + 1) : withoutDigest;
}

function componentStatusMeta(item: SystemComponent): { label: string; tone: StatusTone } {
  if (item.phase === "Succeeded") return { label: "已完成", tone: "neutral" };
  if (item.ready && item.phase === "Running") return { label: "就绪", tone: "success" };
  if (item.phase === "Running" || item.phase === "Pending") return { label: item.phase === "Pending" ? "启动中" : "未就绪", tone: "warning" };
  return { label: item.phase || "异常", tone: "danger" };
}

export function SystemStatusPage() {
  const session = useQuery(sessionOptions);
  const disabled = session.data?.systemStatusDisabled === true;
  const query = useRPC(
    InventoryService.method.listSystemComponents,
    {},
    { enabled: !disabled, refetchInterval: 15000 },
  );
  const [selected, setSelected] = useState<SystemComponent | null>(null);

  const components = query.data?.components ?? [];
  const summary = useMemo(() => {
    const running = components.filter((c) => c.phase !== "Succeeded");
    const readyCount = running.filter((c) => c.ready).length;
    const totalRestarts = components.reduce((acc, c) => acc + c.restarts, 0);
    return { total: components.length, runningTotal: running.length, readyCount, totalRestarts };
  }, [components]);

  if (disabled) {
    return (
      <section className="section space-y-4">
        <Notice>当前实例已通过控制面启动参数关闭系统组件只读观测（托管控制面模式）。</Notice>
      </section>
    );
  }

  return (
    <div className="space-y-6">
      <section className="section space-y-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="section-title">系统组件状态</h2>
              <Badge variant="outline">yumme-system</Badge>
              <Badge variant="secondary">只读观测</Badge>
            </div>
            <p className="mt-1 text-sm text-muted-foreground">
              预设展示当前集群中 Yumme 控制面、执行内核、数据面与 Traefik 网关的运行状态与容器日志；受控重启与一键升级将于后续版本提供。
            </p>
            {query.data?.observedAt && (
              <p className="mt-1 text-xs text-muted-foreground">
                worker 最近上报于 <RelativeTime value={query.data.observedAt} />
              </p>
            )}
          </div>
          <Button size="sm" variant="outline" disabled={query.isFetching} onClick={() => void query.refetch()}>
            <RefreshCw className={query.isFetching ? "animate-spin" : ""} />
            刷新状态
          </Button>
        </div>

        <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
          <div className="rounded-lg border border-border bg-card p-3">
            <div className="text-xs text-muted-foreground">常驻组件就绪</div>
            <div className="mt-1 text-lg font-semibold tabular-nums text-foreground">
              {summary.readyCount} / {summary.runningTotal}
            </div>
          </div>
          <div className="rounded-lg border border-border bg-card p-3">
            <div className="text-xs text-muted-foreground">全部观测对象</div>
            <div className="mt-1 text-lg font-semibold tabular-nums text-foreground">{summary.total}</div>
          </div>
          <div className="rounded-lg border border-border bg-card p-3">
            <div className="text-xs text-muted-foreground">累计重启次数</div>
            <div className="mt-1 text-lg font-semibold tabular-nums text-foreground">{summary.totalRestarts}</div>
          </div>
          <div className="rounded-lg border border-border bg-card p-3">
            <div className="text-xs text-muted-foreground">观测范围</div>
            <div className="mt-1 flex items-center gap-1.5 text-sm font-medium text-foreground">
              <Activity className="size-4 text-muted-foreground" />
              只读 · 零密钥暴露
            </div>
          </div>
        </div>

        <QueryState query={query} fallback={<TableSkeleton rows={6} cols={6} />}>
          {query.data?.reason ? (
            <Notice>{query.data.reason}</Notice>
          ) : components.length === 0 ? (
            <Empty
              title="未发现平台系统组件"
              description="当前执行集群的 yumme-system 命名空间暂无运行中的 Pod（控制面外迁或尚未容器化部署时属正常情况）。"
            />
          ) : (
            <>
              {query.data?.truncated && (
                <Notice tone="warning">系统组件 Pod 超过单次上报上限，当前显示前 64 个。</Notice>
              )}
              <DataTable
                rows={components}
                label="系统组件运行状态列表"
                columns={[
                  {
                    id: "component",
                    title: "组件",
                    cell: (item) => (
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="font-medium text-foreground">{item.name}</span>
                          <Badge variant="outline" className="text-[11px]">
                            {item.namespace}
                          </Badge>
                        </div>
                        <div className="mt-0.5 text-xs text-muted-foreground">
                          {COMPONENT_ROLES[item.name] ?? item.podName}
                        </div>
                      </div>
                    ),
                  },
                  {
                    id: "image",
                    title: "镜像版本",
                    cell: (item) => (
                      <div className="min-w-0">
                        <code className="inline-code" title={item.image}>
                          {shortImageTag(item.image)}
                        </code>
                        <div className="mt-0.5 truncate text-xs text-muted-foreground" title={item.podName}>
                          {item.podName}
                        </div>
                      </div>
                    ),
                  },
                  {
                    id: "status",
                    title: "状态",
                    cell: (item) => {
                      const meta = componentStatusMeta(item);
                      return <StatusBadge label={meta.label} tone={meta.tone} />;
                    },
                  },
                  {
                    id: "restarts",
                    title: "重启",
                    cell: (item) =>
                      item.restarts > 0 ? (
                        <StatusBadge label={`${item.restarts} 次`} tone="warning" />
                      ) : (
                        <span className="tabular-nums text-xs text-muted-foreground">0</span>
                      ),
                  },
                  {
                    id: "node",
                    title: "节点与启动时间",
                    cell: (item) => (
                      <div className="text-xs">
                        <div className="font-medium text-foreground">{item.nodeName || "—"}</div>
                        <div className="text-muted-foreground">
                          {item.startedAt ? <RelativeTime value={item.startedAt} /> : "—"}
                        </div>
                      </div>
                    ),
                  },
                  {
                    id: "actions",
                    title: "操作",
                    cell: (item) => (
                      <Button size="sm" variant="outline" onClick={() => setSelected(item)}>
                        <ScrollText />
                        查看日志
                      </Button>
                    ),
                  },
                ]}
              />
            </>
          )}
        </QueryState>
      </section>

      <SystemLogDialog component={selected} onOpenChange={(open) => !open && setSelected(null)} />
    </div>
  );
}

function SystemLogDialog({
  component,
  onOpenChange,
}: {
  component: SystemComponent | null;
  onOpenChange: (open: boolean) => void;
}) {
  const [tailLines, setTailLines] = useState("200");
  const [previous, setPrevious] = useState(false);
  const [filter, setFilter] = useState("");

  const logQuery = useRPC(
    InventoryService.method.readSystemComponentLogs,
    {
      namespace: component?.namespace ?? "",
      podName: component?.podName ?? "",
      container: component?.container ?? "",
      tailLines: Number(tailLines) || 200,
      previous,
    },
    { enabled: component !== null },
  );

  const rawText = logQuery.data?.content ?? "";
  const displayedText = useMemo(() => {
    const term = filter.trim().toLocaleLowerCase();
    if (!term || !rawText) return rawText;
    return rawText
      .split("\n")
      .filter((line) => line.toLocaleLowerCase().includes(term))
      .join("\n");
  }, [rawText, filter]);

  async function copyLogs() {
    if (!displayedText) return;
    try {
      await navigator.clipboard.writeText(displayedText);
      toast.success("日志已复制到剪贴板");
    } catch {
      toast.error("复制失败，请手动选中复制");
    }
  }

  return (
    <Dialog
      open={component !== null}
      onOpenChange={(open) => {
        if (!open) {
          setPrevious(false);
          setFilter("");
        }
        onOpenChange(open);
      }}
    >
      <DialogContent className="max-w-4xl">
        <DialogHeader>
          <DialogTitle>组件容器日志 · {component?.name ?? ""}</DialogTitle>
          <DialogDescription>
            {component
              ? `${component.namespace} / ${component.podName}${component.container ? ` (${component.container})` : ""}`
              : ""}
          </DialogDescription>
        </DialogHeader>

        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <Select value={tailLines} onValueChange={setTailLines}>
              <SelectTrigger className="w-28" aria-label="拉取行数">
                <SelectValue placeholder="尾部行数" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="100">最近 100 行</SelectItem>
                <SelectItem value="200">最近 200 行</SelectItem>
                <SelectItem value="500">最近 500 行</SelectItem>
                <SelectItem value="1000">最近 1000 行</SelectItem>
              </SelectContent>
            </Select>

            <label className="flex cursor-pointer items-center gap-2 rounded-md border border-border px-2.5 py-1.5 text-xs text-foreground">
              <Switch checked={previous} onCheckedChange={setPrevious} aria-label="查看上次退出容器日志" />
              <span>上次退出日志</span>
            </label>

            <div className="relative w-48">
              <Search className="pointer-events-none absolute left-2.5 top-2.5 size-3.5 text-muted-foreground" />
              <Input
                value={filter}
                onChange={(e) => setFilter(e.target.value)}
                placeholder="筛选关键字..."
                className="h-8 pl-8 text-xs"
                aria-label="筛选日志关键字"
              />
            </div>
          </div>

          <div className="flex items-center gap-2">
            <Button size="sm" variant="outline" disabled={!displayedText} onClick={() => void copyLogs()}>
              <Copy />
              复制
            </Button>
            <Button size="sm" variant="outline" disabled={logQuery.isFetching} onClick={() => void logQuery.refetch()}>
              <RefreshCw className={logQuery.isFetching ? "animate-spin" : ""} />
              刷新
            </Button>
          </div>
        </div>

        <QueryState query={logQuery} fallback={<TableSkeleton rows={5} cols={1} />}>
          {logQuery.data?.reason ? (
            <Notice>{logQuery.data.reason}</Notice>
          ) : (
            <div className="space-y-2">
              {logQuery.data?.truncated && (
                <Notice tone="warning">单次日志已达到 128 KiB 上限并截断，可减少行数或结合关键字查看。</Notice>
              )}
              {displayedText ? (
                <pre className="max-h-[55vh] overflow-auto rounded-md border border-border bg-muted/40 p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap break-all text-foreground">
                  {displayedText}
                </pre>
              ) : (
                <Empty
                  title={filter.trim() ? "没有匹配的日志行" : "暂无日志输出"}
                  description={filter.trim() ? "尝试清空或调整筛选关键字。" : "该容器当前窗口内尚未输出标准日志。"}
                />
              )}
            </div>
          )}
        </QueryState>
      </DialogContent>
    </Dialog>
  );
}
