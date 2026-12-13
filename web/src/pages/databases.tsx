import { useEffect, useMemo, useState } from "react";
import { createClient } from "@connectrpc/connect";
import { useQueryClient } from "@tanstack/react-query";
import { Check, Copy, Database, Eye, EyeOff, LoaderCircle, Plus, RefreshCw } from "lucide-react";
import { toast } from "sonner";
import {
  DatabaseService,
  type ManagedDatabase,
  type RevealDatabaseCredentialsResponse,
} from "../gen/platform/v1/database_pb";
import { can, errorMessage, platform } from "../lib/platform";
import { invalidateMethods, useRPC } from "../lib/queries";
import type { StatusMeta } from "../lib/status";
import { DataTable, Empty, Heading, Notice, QueryState, resourceName } from "../components/console-kit";
import { TableSkeleton } from "../components/skeletons";
import { StatusBadge } from "../components/status-badge";
import { RelativeTime } from "../components/relative-time";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { Label } from "../components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../components/ui/select";
import { Switch } from "../components/ui/switch";
import { useWorkspace } from "./workspaces";

// Engine catalog mirrors the control-plane provisioning templates (see platform.v1 database.proto).
const ENGINE_META: Record<string, { label: string; version: string }> = {
  POSTGRES: { label: "PostgreSQL", version: "18" },
  REDIS: { label: "Redis", version: "8" },
  MYSQL: { label: "MySQL", version: "8.4" },
};

// Transient lifecycle states that keep the 5s polling loop alive.
const TRANSIENT_STATES = new Set(["PENDING", "PROVISIONING", "DELETING"]);

const STATE_META: Record<string, StatusMeta> = {
  PENDING: { label: "准备中", tone: "info", pulse: true },
  PROVISIONING: { label: "准备中", tone: "info", pulse: true },
  RUNNING: { label: "运行中", tone: "success" },
  STOPPED: { label: "已停止", tone: "neutral" },
  FAILED: { label: "失败", tone: "danger" },
  DELETING: { label: "删除中", tone: "warning", pulse: true },
};

function databaseStateMeta(state: string): StatusMeta {
  return STATE_META[state] ?? { label: state || "状态未知", tone: "neutral" };
}

function engineLabel(engine: string): string {
  return ENGINE_META[engine]?.label ?? engine;
}

async function copyText(value: string, success: string) {
  try {
    await navigator.clipboard.writeText(value);
    toast.success(success);
  } catch {
    toast.error("复制失败，请手动选中复制");
  }
}

// Resource limits mirror the managed_databases CHECK constraints in the v0.2.0 migration.
const STORAGE_RANGE = { min: 1, max: 100 };
const CPU_RANGE = { min: 100, max: 8000 };
const MEMORY_RANGE = { min: 128, max: 16384 };

function parseIntInRange(value: string, range: { min: number; max: number }): number | null {
  const parsed = Number(value);
  if (!Number.isInteger(parsed) || parsed < range.min || parsed > range.max) return null;
  return parsed;
}

/**
 * Workspace-level one-click managed databases page.
 * Works both inside the workspace route layout (via `DatabasesRoute`) and with explicit props.
 */
export function WorkspaceDatabasesPage({ workspaceId, canManage }: { workspaceId: string; canManage: boolean }) {
  const client = useQueryClient();
  const databases = useMemo(() => createClient(DatabaseService, platform.transport), []);
  const [poll, setPoll] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [credentialsTarget, setCredentialsTarget] = useState<ManagedDatabase | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<ManagedDatabase | null>(null);
  const [statePendingId, setStatePendingId] = useState("");
  const query = useRPC(DatabaseService.method.listDatabases, { workspaceId, limit: 50, cursor: "" }, { refetchInterval: poll ? 5000 : false });
  const rows = useMemo(() => query.data?.databases ?? [], [query.data]);

  // Poll gently only while some database is still provisioning or deleting.
  useEffect(() => {
    setPoll(rows.some((row) => TRANSIENT_STATES.has(row.observedState)));
  }, [rows]);

  async function changeState(row: ManagedDatabase, action: "START" | "STOP" | "RESTART") {
    if (statePendingId) return;
    setStatePendingId(row.id);
    try {
      await databases.changeDatabaseState({ workspaceId, databaseId: row.id, action });
      const label = action === "START" ? "启动" : action === "STOP" ? "停止" : "重启";
      toast.success(`已向数据库「${row.name}」发送${label}指令`);
      // Refresh once so a freshly transient observed state turns the 5s polling loop back on.
      await invalidateMethods(client, ["ListDatabases"]);
    } catch (reason) {
      toast.error(errorMessage(reason));
    } finally {
      setStatePendingId("");
    }
  }

  return (
    <div className="page">
      <Heading
        title="托管数据库"
        description="在工作空间内一键开通 PostgreSQL、Redis 或 MySQL 托管实例，默认仅集群内网访问，凭据查看将记入审计日志。"
        action={
          <>
            <Button size="sm" variant="outline" disabled={query.isFetching} onClick={() => void query.refetch()}>
              <RefreshCw className={query.isFetching ? "animate-spin" : ""} />
              刷新
            </Button>
            {canManage && (
              <Button size="sm" onClick={() => setCreateOpen(true)}>
                <Plus />
                创建数据库
              </Button>
            )}
          </>
        }
      />

      <section className="section space-y-4">
        <QueryState query={query} fallback={<TableSkeleton rows={4} cols={6} />}>
          {rows.length === 0 ? (
            <Empty
              icon={<Database />}
              title="暂无托管数据库"
              description={
                canManage
                  ? "创建第一个托管数据库实例，控制面将自动完成部署、持久卷与服务发现，应用可通过集群内网地址直接连接。"
                  : "当前工作空间还没有托管数据库实例，联系空间管理员创建。"
              }
            >
              {canManage && (
                <Button size="sm" onClick={() => setCreateOpen(true)}>
                  <Plus />
                  创建数据库
                </Button>
              )}
            </Empty>
          ) : (
            <DataTable
              rows={rows}
              label="托管数据库列表"
              columns={[
                {
                  id: "name",
                  title: "名称",
                  cell: (row) => (
                    <div className="min-w-0">
                      <div className="font-medium text-foreground">{row.name}</div>
                      <div className="mt-0.5 text-xs text-muted-foreground">
                        创建于 <RelativeTime value={row.createdAt} />
                      </div>
                    </div>
                  ),
                },
                {
                  id: "engine",
                  title: "引擎与版本",
                  cell: (row) => (
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="font-medium text-foreground">{engineLabel(row.engine)}</span>
                      <Badge variant="outline">{row.version}</Badge>
                    </div>
                  ),
                },
                {
                  id: "state",
                  title: "运行状态",
                  cell: (row) => {
                    const meta = databaseStateMeta(row.observedState);
                    return (
                      <div className="min-w-0">
                        <StatusBadge label={meta.label} tone={meta.tone} pulse={meta.pulse} />
                        {row.lastError && (
                          <div className="mt-0.5 max-w-56 truncate text-xs text-destructive" title={row.lastError}>
                            {row.lastError}
                          </div>
                        )}
                      </div>
                    );
                  },
                },
                {
                  id: "spec",
                  title: "规格",
                  cell: (row) => (
                    <span className="tabular-nums text-xs text-muted-foreground">
                      CPU {row.cpuMillis}m · 内存 {row.memoryMib} MiB · 存储 {row.storageSizeGib} GiB
                    </span>
                  ),
                },
                {
                  id: "address",
                  title: "集群内网地址",
                  cell: (row) =>
                    row.serviceHost ? (
                      <div className="flex items-center gap-1.5">
                        <code className="inline-code" title={`${row.serviceHost}:${row.servicePort}`}>
                          {row.serviceHost}:{row.servicePort}
                        </code>
                        <Button
                          size="icon"
                          variant="ghost"
                          className="size-6"
                          aria-label={`复制数据库 ${row.name} 内网地址`}
                          onClick={() => void copyText(`${row.serviceHost}:${row.servicePort}`, "内网地址已复制到剪贴板")}
                        >
                          <Copy />
                        </Button>
                      </div>
                    ) : (
                      <span className="text-xs text-muted-foreground">—</span>
                    ),
                },
                {
                  id: "actions",
                  title: "操作",
                  cell: (row) => {
                    const transient = TRANSIENT_STATES.has(row.observedState);
                    const busy = statePendingId === row.id;
                    return (
                      <div className="flex flex-wrap items-center gap-1.5">
                        {canManage && (
                          <Button size="sm" variant="outline" onClick={() => setCredentialsTarget(row)}>
                            连接信息
                          </Button>
                        )}
                        {canManage && !transient && row.observedState !== "RUNNING" && (
                          <Button size="sm" variant="outline" disabled={!!statePendingId && !busy} onClick={() => void changeState(row, "START")}>
                            {busy ? "处理中…" : "启动"}
                          </Button>
                        )}
                        {canManage && row.observedState === "RUNNING" && (
                          <>
                            <Button size="sm" variant="outline" disabled={!!statePendingId && !busy} onClick={() => void changeState(row, "STOP")}>
                              {busy ? "处理中…" : "停止"}
                            </Button>
                            <Button size="sm" variant="outline" disabled={!!statePendingId && !busy} onClick={() => void changeState(row, "RESTART")}>
                              {busy ? "处理中…" : "重启"}
                            </Button>
                          </>
                        )}
                        {canManage && (
                          <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" onClick={() => setDeleteTarget(row)}>
                            删除
                          </Button>
                        )}
                      </div>
                    );
                  },
                },
              ]}
            />
          )}
        </QueryState>
      </section>

      <CreateDatabaseDialog
        workspaceId={workspaceId}
        open={createOpen}
        onOpenChange={(open) => {
          setCreateOpen(open);
          if (!open) void query.refetch();
        }}
      />
      <CredentialsDialog workspaceId={workspaceId} database={credentialsTarget} onClose={() => setCredentialsTarget(null)} />
      <DeleteDatabaseDialog workspaceId={workspaceId} database={deleteTarget} onClose={() => setDeleteTarget(null)} />
    </div>
  );
}

/** Route wrapper mounted under the workspace layout (resolves the current workspace from context). */
export function DatabasesRoute() {
  const workspace = useWorkspace();
  return <WorkspaceDatabasesPage workspaceId={workspace.id} canManage={can(workspace, "workspace:write")} />;
}

function CreateDatabaseDialog({
  workspaceId,
  open,
  onOpenChange,
}: {
  workspaceId: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const client = useQueryClient();
  const databases = useMemo(() => createClient(DatabaseService, platform.transport), []);
  const [name, setName] = useState("");
  const [engine, setEngine] = useState("POSTGRES");
  const [databaseName, setDatabaseName] = useState("app");
  const [storage, setStorage] = useState("2");
  const [cpu, setCpu] = useState("250");
  const [memory, setMemory] = useState("256");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");

  function reset() {
    setName("");
    setEngine("POSTGRES");
    setDatabaseName("app");
    setStorage("2");
    setCpu("250");
    setMemory("256");
    setError("");
  }

  // Switching the engine re-applies the recommended memory default (MySQL ships larger).
  function pickEngine(next: string) {
    setEngine(next);
    setMemory(next === "MYSQL" ? "512" : "256");
  }

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (pending) return;
    const nameCheck = resourceName.safeParse(name.trim());
    if (!nameCheck.success) {
      setError(nameCheck.error.issues[0]?.message ?? "名称格式不符合要求");
      return;
    }
    const storageGib = parseIntInRange(storage.trim(), STORAGE_RANGE);
    if (storageGib === null) {
      setError(`存储容量须为 ${STORAGE_RANGE.min}～${STORAGE_RANGE.max} 的整数 GiB`);
      return;
    }
    const cpuMillis = parseIntInRange(cpu.trim(), CPU_RANGE);
    if (cpuMillis === null) {
      setError(`CPU 限额须为 ${CPU_RANGE.min}～${CPU_RANGE.max} 的整数 millicores`);
      return;
    }
    const memoryMib = parseIntInRange(memory.trim(), MEMORY_RANGE);
    if (memoryMib === null) {
      setError(`内存限额须为 ${MEMORY_RANGE.min}～${MEMORY_RANGE.max} 的整数 MiB`);
      return;
    }
    const isRedis = engine === "REDIS";
    if (!isRedis && !/^[a-z][a-z0-9_]{0,62}$/.test(databaseName.trim())) {
      setError("数据库名须为小写字母开头、仅含小写字母、数字或下划线，最长 63 位");
      return;
    }
    setPending(true);
    setError("");
    try {
      await databases.createDatabase({
        workspaceId,
        name: name.trim(),
        engine,
        version: ENGINE_META[engine]?.version ?? "",
        storageSizeGib: storageGib,
        cpuMillis,
        memoryMib,
        databaseName: isRedis ? "" : databaseName.trim(),
      });
      await invalidateMethods(client, ["ListDatabases"]);
      toast.success(`已创建数据库「${name.trim()}」，正在准备实例`);
      reset();
      onOpenChange(false);
    } catch (reason) {
      setError(errorMessage(reason));
    } finally {
      setPending(false);
    }
  }

  const isRedis = engine === "REDIS";
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!pending) {
          onOpenChange(next);
          if (!next) reset();
        }
      }}
    >
      <DialogContent className="max-h-[90dvh] w-[calc(100%-2rem)] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>创建数据库</DialogTitle>
          <DialogDescription>
            实例将部署到当前工作空间的运行命名空间，仅提供集群内网访问地址，不暴露公网入口。
          </DialogDescription>
        </DialogHeader>
        <form className="space-y-4" noValidate onSubmit={(event) => void submit(event)}>
          <div className="space-y-1.5">
            <div className="flex items-center gap-1">
              <Label htmlFor="create-db-name">名称</Label>
              <span aria-hidden="true" className="text-sm leading-none text-destructive">
                *
              </span>
            </div>
            <Input
              id="create-db-name"
              aria-required="true"
              value={name}
              placeholder="例如 order-db"
              autoComplete="off"
              disabled={pending}
              onChange={(event) => setName(event.target.value)}
            />
            <p className="text-xs leading-relaxed text-muted-foreground">小写字母、数字、单中划线，最长 30 位。</p>
          </div>

          <div className="space-y-1.5">
            <Label>引擎</Label>
            <Select value={engine} onValueChange={pickEngine}>
              <SelectTrigger aria-label="数据库引擎">
                <SelectValue placeholder="选择引擎" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="POSTGRES">PostgreSQL（postgres:18）</SelectItem>
                <SelectItem value="REDIS">Redis（redis:8）</SelectItem>
                <SelectItem value="MYSQL">MySQL（mysql:8.4）</SelectItem>
              </SelectContent>
            </Select>
          </div>

          {!isRedis && (
            <div className="space-y-1.5">
              <Label htmlFor="create-db-database-name">数据库名</Label>
              <Input
                id="create-db-database-name"
                value={databaseName}
                autoComplete="off"
                disabled={pending}
                onChange={(event) => setDatabaseName(event.target.value)}
              />
              <p className="text-xs leading-relaxed text-muted-foreground">实例内创建的业务数据库名，默认 app；Redis 无需填写。</p>
            </div>
          )}

          <div className="grid gap-4 sm:grid-cols-3">
            <div className="space-y-1.5">
              <Label htmlFor="create-db-storage">存储（GiB）</Label>
              <Input
                id="create-db-storage"
                inputMode="numeric"
                value={storage}
                autoComplete="off"
                disabled={pending}
                onChange={(event) => setStorage(event.target.value)}
              />
              <p className="text-xs text-muted-foreground">1～100，默认 2</p>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="create-db-cpu">CPU（m）</Label>
              <Input
                id="create-db-cpu"
                inputMode="numeric"
                value={cpu}
                autoComplete="off"
                disabled={pending}
                onChange={(event) => setCpu(event.target.value)}
              />
              <p className="text-xs text-muted-foreground">100～8000，默认 250</p>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="create-db-memory">内存（MiB）</Label>
              <Input
                id="create-db-memory"
                inputMode="numeric"
                value={memory}
                autoComplete="off"
                disabled={pending}
                onChange={(event) => setMemory(event.target.value)}
              />
              <p className="text-xs text-muted-foreground">128～16384，默认 {engine === "MYSQL" ? "512" : "256"}</p>
            </div>
          </div>

          {error && <Notice tone="error">{error}</Notice>}
          <DialogFooter>
            <Button type="button" variant="outline" disabled={pending} onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" disabled={pending}>
              {pending ? (
                <>
                  <LoaderCircle className="animate-spin" />
                  正在创建…
                </>
              ) : (
                "创建数据库"
              )}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function CredentialsDialog({
  workspaceId,
  database,
  onClose,
}: {
  workspaceId: string;
  database: ManagedDatabase | null;
  onClose: () => void;
}) {
  const databases = useMemo(() => createClient(DatabaseService, platform.transport), []);
  const [creds, setCreds] = useState<RevealDatabaseCredentialsResponse | null>(null);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [showPassword, setShowPassword] = useState(false);

  // Credentials are revealed on demand every time the dialog opens (audited on the server).
  useEffect(() => {
    if (!database) return;
    setPending(true);
    setError("");
    setCreds(null);
    setShowPassword(false);
    databases
      .revealDatabaseCredentials({ workspaceId, databaseId: database.id })
      .then(setCreds)
      .catch((reason) => setError(errorMessage(reason)))
      .finally(() => setPending(false));
  }, [database, workspaceId, databases]);

  const address = creds ? `${creds.host}:${creds.port}` : "";
  return (
    <Dialog open={database !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[90dvh] w-[calc(100%-2rem)] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>连接信息 · {database?.name ?? ""}</DialogTitle>
          <DialogDescription>{engineLabel(database?.engine ?? "")} 实例的集群内网连接凭据，请勿泄露到公共渠道。</DialogDescription>
        </DialogHeader>

        {pending && <Notice>正在获取连接凭据…</Notice>}
        {error && <Notice tone="error">{error}</Notice>}

        {creds && (
          <div className="space-y-3">
            <Notice>查看连接凭据已记入审计日志。</Notice>
            <CredentialRow
              label="连接地址"
              value={creds.connectionUrl}
              copyLabel="复制连接地址"
              success="连接地址已复制到剪贴板"
            />
            <CredentialRow label="主机与端口" value={address} copyLabel="复制主机端口" success="主机与端口已复制到剪贴板" mono />
            <CredentialRow label="用户名" value={creds.username} copyLabel="复制用户名" success="用户名已复制到剪贴板" mono />
            {!database || database.engine === "REDIS" ? null : (
              <CredentialRow label="数据库名" value={creds.databaseName} copyLabel="复制数据库名" success="数据库名已复制到剪贴板" mono />
            )}
            <CredentialRow
              label="密码"
              value={showPassword ? creds.password : "••••••••••••"}
              displayValue={showPassword ? creds.password : undefined}
              copyValue={creds.password}
              copyLabel="复制密码"
              success="密码已复制到剪贴板"
              action={
                <Button
                  size="icon"
                  variant="ghost"
                  className="size-7"
                  aria-label={showPassword ? "隐藏密码" : "显示密码"}
                  onClick={() => setShowPassword((value) => !value)}
                >
                  {showPassword ? <EyeOff /> : <Eye />}
                </Button>
              }
            />
          </div>
        )}

        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            关闭
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function CredentialRow({
  label,
  value,
  displayValue,
  copyValue,
  copyLabel,
  success,
  mono = true,
  action,
}: {
  label: string;
  value: string;
  displayValue?: string;
  copyValue?: string;
  copyLabel: string;
  success: string;
  mono?: boolean;
  action?: React.ReactNode;
}) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-surface-subtle/50 px-3 py-2">
      <div className="min-w-0 flex-1">
        <div className="text-xs text-muted-foreground">{label}</div>
        <code className={`mt-0.5 block break-all text-sm text-foreground ${mono ? "font-mono" : ""}`} title={value}>
          {displayValue ?? value}
        </code>
      </div>
      <div className="flex shrink-0 items-center gap-1">
        {action}
        <Button
          size="icon"
          variant="ghost"
          className="size-7"
          aria-label={copyLabel}
          onClick={async () => {
            await copyText(copyValue ?? value, success);
            setCopied(true);
          }}
        >
          {copied ? <Check className="text-success" /> : <Copy />}
        </Button>
      </div>
    </div>
  );
}

function DeleteDatabaseDialog({
  workspaceId,
  database,
  onClose,
}: {
  workspaceId: string;
  database: ManagedDatabase | null;
  onClose: () => void;
}) {
  const client = useQueryClient();
  const databases = useMemo(() => createClient(DatabaseService, platform.transport), []);
  const [confirmName, setConfirmName] = useState("");
  const [deleteVolume, setDeleteVolume] = useState(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");

  // Reset guarded inputs each time the dialog is (re)opened for a database.
  useEffect(() => {
    setConfirmName("");
    setDeleteVolume(false);
    setError("");
  }, [database]);

  const matched = !!database && confirmName === database.name;

  async function submit() {
    if (!database || !matched || pending) return;
    setPending(true);
    setError("");
    try {
      await databases.deleteDatabase({
        workspaceId,
        databaseId: database.id,
        deleteVolume,
        confirmName,
      });
      await invalidateMethods(client, ["ListDatabases"]);
      toast.success(`已删除数据库「${database.name}」`);
      onClose();
    } catch (reason) {
      setError(errorMessage(reason));
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog
      open={database !== null}
      onOpenChange={(open) => {
        if (!pending && !open) onClose();
      }}
    >
      <DialogContent className="max-h-[90dvh] w-[calc(100%-2rem)] overflow-y-auto sm:max-w-md">
        <DialogHeader>
          <DialogTitle>删除数据库 · {database?.name ?? ""}</DialogTitle>
          <DialogDescription>删除操作立即生效且不可恢复，应用将失去该数据库连接。</DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <label className="block space-y-2 text-sm">
            <span>
              输入名称以确认（<code className="inline-code">{database?.name ?? ""}</code>）
            </span>
            <Input
              value={confirmName}
              autoComplete="off"
              disabled={pending}
              aria-label="确认删除数据库"
              onChange={(event) => setConfirmName(event.target.value)}
            />
          </label>

          <div className="flex items-start justify-between gap-3 rounded-lg border border-border px-3 py-2.5">
            <div className="min-w-0">
              <p className="text-sm font-medium text-foreground">同时删除持久卷数据（PVC）</p>
              <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">
                关闭时仅删除实例并保留持久卷，重新创建同名数据库可复用数据；开启将彻底清除全部数据。
              </p>
            </div>
            <Switch
              checked={deleteVolume}
              disabled={pending}
              aria-label="同时删除持久卷数据（PVC）"
              onCheckedChange={setDeleteVolume}
            />
          </div>

          {error && <Notice tone="error">{error}</Notice>}
        </div>

        <DialogFooter>
          <Button variant="outline" disabled={pending} onClick={onClose}>
            取消
          </Button>
          <Button variant="destructive" disabled={pending || !matched} onClick={() => void submit()}>
            {pending ? (
              <>
                <LoaderCircle className="animate-spin" />
                正在删除…
              </>
            ) : (
              "确认删除"
            )}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
