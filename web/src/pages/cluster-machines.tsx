import { RefreshCw } from "lucide-react";
import { InventoryService } from "../gen/platform/v1/inventory_pb";
import { Button } from "../components/ui/button";
import { DataTable, Notice, QueryState } from "../components/console-kit";
import { RelativeTime } from "../components/relative-time";
import { TableSkeleton } from "../components/skeletons";
import { StatusBadge } from "../components/status-badge";
import { useRPC } from "../lib/queries";

function formatNodeCapacity(cpuMillis: bigint, memoryMib: bigint): string {
  const parts: string[] = [];
  if (cpuMillis > 0n) {
    const cores = Number(cpuMillis) / 1000;
    parts.push(`${Number.isInteger(cores) ? cores : cores.toFixed(1)}C`);
  }
  if (memoryMib > 0n) {
    const gib = Number(memoryMib) / 1024;
    parts.push(gib >= 1 ? `${gib >= 10 ? gib.toFixed(0) : gib.toFixed(1)} GiB` : `${memoryMib.toString()} MiB`);
  }
  return parts.length > 0 ? parts.join(" / ") : "—";
}

export function ClusterMachines() {
  const query = useRPC(InventoryService.method.listClusterMachines, {}, { refetchInterval: 15000 });
  return (
    <section className="section space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="section-title">集群机器</h3>
          {query.data?.observedAt && (
            <p className="mt-0.5 text-xs text-muted-foreground">
              worker 最近上报于 <RelativeTime value={query.data.observedAt} />
            </p>
          )}
        </div>
        <Button size="sm" variant="outline" disabled={query.isFetching} onClick={() => void query.refetch()}>
          <RefreshCw className={query.isFetching ? "animate-spin" : ""} />
          刷新机器清单
        </Button>
      </div>
      <QueryState query={query} fallback={<TableSkeleton rows={2} cols={6} />}>
        {query.data?.reason ? (
          <Notice>{query.data.reason}</Notice>
        ) : (
          <>
            {query.data?.truncated && <Notice tone="warning">集群机器超过单次上报上限，当前显示前 256 台。</Notice>}
            <DataTable
              rows={query.data?.machines ?? []}
              label="集群机器清单"
              columns={[
                { id: "name", title: "机器", cell: (node) => <span className="break-all font-medium">{node.name}</span> },
                { id: "platform", title: "系统与架构", cell: (node) => <code className="inline-code">{node.os}/{node.arch}</code> },
                { id: "capacity", title: "规格", cell: (node) => <span className="tabular-nums text-xs">{formatNodeCapacity(node.cpuMillis, node.memoryMib)}</span> },
                { id: "kubelet", title: "Kubelet 版本", cell: (node) => <span className="tabular-nums text-xs">{node.kubeletVersion || "—"}</span> },
                {
                  id: "ready",
                  title: "就绪状态",
                  cell: (node) => <StatusBadge label={node.ready ? "就绪" : "未就绪"} tone={node.ready ? "success" : "warning"} />,
                },
                {
                  id: "schedule",
                  title: "调度状态",
                  cell: (node) => (
                    <StatusBadge
                      label={node.schedulable ? "可调度" : "已封锁"}
                      tone={node.schedulable ? "success" : "warning"}
                    />
                  ),
                },
              ]}
            />
          </>
        )}
      </QueryState>
    </section>
  );
}
