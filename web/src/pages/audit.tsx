import { FileClock } from "lucide-react";
import { DataTable, Empty, Pager, QueryState } from "../components/console-kit";
import { CopyableValue } from "../components/copyable-value";
import { RelativeTime } from "../components/relative-time";
import { TableSkeleton } from "../components/skeletons";
import { StatusFromMeta } from "../components/status-badge";
import { AuditService } from "../gen/platform/v1/audit_pb";
import { useRPC } from "../lib/queries";
import { auditActionLabel, auditObjectTypeLabel, auditResultMeta } from "../lib/status";
import { Tooltip, TooltipContent, TooltipTrigger } from "../components/ui/tooltip";

export function AuditEvents({
  workspaceId = "",
  cursor,
  onPage,
}: {
  workspaceId?: string;
  cursor: string;
  onPage: (cursor: string) => void;
}) {
  const query = useRPC(AuditService.method.listAuditEvents, { workspaceId, limit: 24, cursor });
  const title = workspaceId ? "空间审计" : "全局审计";
  return (
    <div className="stack">
      <div>
        <h2 className="text-lg font-semibold">{title}</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          {workspaceId ? "仅记录本空间内的业务与成员授权操作。" : "记录实例全量管理、身份安全与业务变更审计事实。"}
        </p>
      </div>
      <QueryState query={query} fallback={<TableSkeleton rows={5} cols={5} />}>
        {query.data?.events.length ? (
          <>
            <DataTable
              label={title}
              rows={query.data.events}
              columns={[
                {
                  id: "time",
                  title: "时间",
                  cell: (event) => <RelativeTime value={event.createdAt} className="text-xs text-muted-foreground" />,
                },
                {
                  id: "actor",
                  title: "操作者",
                  cell: (event) =>
                    event.actorUsername ? (
                      <Tooltip>
                        <TooltipTrigger asChild>
                          <span className="font-medium">{event.actorUsername}</span>
                        </TooltipTrigger>
                        <TooltipContent className="font-mono text-[11px]">ID: {event.actorId}</TooltipContent>
                      </Tooltip>
                    ) : (
                      <code className="inline-code">{event.actorId || "系统"}</code>
                    ),
                },
                {
                  id: "action",
                  title: "操作",
                  cell: (event) => (
                    <div>
                      <p className="text-sm font-medium">{auditActionLabel(event.action)}</p>
                      {auditActionLabel(event.action) !== event.action && (
                        <code className="text-[11px] text-muted-foreground">{event.action}</code>
                      )}
                    </div>
                  ),
                },
                {
                  id: "object",
                  title: "目标对象",
                  cell: (event) => (
                    <div className="space-y-0.5 text-xs">
                      <p>
                        <span className="text-muted-foreground">{auditObjectTypeLabel(event.objectType)}</span>{" "}
                        <code className="inline-code">{event.objectId}</code>
                      </p>
                      {!workspaceId && event.workspaceId && (
                        <p className="text-muted-foreground">空间 #{event.workspaceId}</p>
                      )}
                    </div>
                  ),
                },
                {
                  id: "result",
                  title: "结果",
                  cell: (event) => <StatusFromMeta meta={auditResultMeta(event.result)} />,
                },
                {
                  id: "trace",
                  title: "追踪 ID",
                  cell: (event) =>
                    event.traceId ? (
                      <CopyableValue value={event.traceId} label="追踪 ID" head={8} tail={4} />
                    ) : (
                      <span className="text-muted-foreground">—</span>
                    ),
                },
              ]}
            />
            <Pager cursor={cursor} nextCursor={query.data.nextCursor} onPage={onPage} />
          </>
        ) : (
          <Empty
            icon={<FileClock className="size-5" />}
            title="暂无审计记录"
            description="关键管理与业务变更操作产生后会在这里实时留痕。"
          />
        )}
      </QueryState>
    </div>
  );
}
