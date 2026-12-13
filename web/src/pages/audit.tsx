import { FileClock } from "lucide-react";
import { useState } from "react";
import { DataTable, Empty, Notice, Pager, QueryState } from "../components/console-kit";
import { Button } from "../components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogTrigger } from "../components/ui/dialog";
import { CopyableValue } from "../components/copyable-value";
import { RelativeTime } from "../components/relative-time";
import { TableSkeleton } from "../components/skeletons";
import { StatusFromMeta } from "../components/status-badge";
import { AuditService } from "../gen/platform/v1/audit_pb";
import { useRPC } from "../lib/queries";
import { auditActionLabel, auditObjectTypeLabel, auditResultMeta } from "../lib/status";
import { Tooltip, TooltipContent, TooltipTrigger } from "../components/ui/tooltip";

// 空对象或空串视为无元数据；解析失败时仍按原文展示。
function hasMetadata(metadataJson: string): boolean {
  if (!metadataJson.trim()) return false;
  try {
    const parsed: unknown = JSON.parse(metadataJson);
    return parsed !== null && typeof parsed === "object" && Object.keys(parsed as object).length > 0;
  } catch {
    return true;
  }
}
function prettyMetadata(metadataJson: string): string {
  try {
    return JSON.stringify(JSON.parse(metadataJson), null, 2);
  } catch {
    return metadataJson;
  }
}

// 非空审计元数据详情弹窗：格式化展示 JSON，便于核对变更前后与附加事实。
function AuditMetadataDialog({ metadataJson }: { metadataJson: string }) {
  const [open, setOpen] = useState(false);
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button type="button" variant="ghost" size="sm" className="h-6 px-2 text-xs">
          详情
        </Button>
      </DialogTrigger>
      <DialogContent className="max-h-[90dvh] w-[calc(100%-2rem)] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>审计元数据</DialogTitle>
          <DialogDescription>该事件记录的附加结构化信息（只读）。</DialogDescription>
        </DialogHeader>
        <pre className="max-h-96 overflow-auto whitespace-pre-wrap break-all rounded-lg border bg-surface-subtle/60 p-3 font-mono text-xs leading-relaxed">
          {prettyMetadata(metadataJson)}
        </pre>
      </DialogContent>
    </Dialog>
  );
}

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
                  cell: (event) => (
                    <div className="flex flex-wrap items-center gap-2">
                      <StatusFromMeta meta={auditResultMeta(event.result)} />
                      {hasMetadata(event.metadataJson) && <AuditMetadataDialog metadataJson={event.metadataJson} />}
                    </div>
                  ),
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
