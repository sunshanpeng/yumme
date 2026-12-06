import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Code, ConnectError } from "@connectrpc/connect";
import { Container, Plus, Server } from "lucide-react";
import { z } from "zod";
import {
  InventoryService,
  type ExecutionNode,
  type RegistryConnection,
  type ExecutionPolicy,
  type WorkspaceAllocation,
  type VerifyRegistryResponse,
} from "../gen/platform/v1/inventory_pb";
import { WorkspaceService } from "../gen/platform/v1/resources_pb";
import { platform } from "../lib/platform";
import { invalidateMethods, useRPC } from "../lib/queries";
import { activeStatusMeta, nodeStatusMeta } from "../lib/status";
import { Button } from "../components/ui/button";
import { Checkbox } from "../components/ui/checkbox";
import { Label } from "../components/ui/label";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "../components/ui/dialog";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../components/ui/select";
import { Switch } from "../components/ui/switch";
import {
  ConfirmAction,
  DataForm,
  DataTable,
  Empty,
  Loading,
  Notice,
  Pager,
  QueryState,
  SecretOnce,
  required,
  type FieldDefinition,
} from "../components/console-kit";
import { CopyableValue } from "../components/copyable-value";
import { DangerSection } from "../components/danger-section";
import { RelativeTime } from "../components/relative-time";
import { TableSkeleton } from "../components/skeletons";
import { StatusBadge, StatusFromMeta } from "../components/status-badge";
import { useCursor } from "./workspaces";
import { ClusterMachines } from "./cluster-machines";

const integer = (min = 1, max = 1_000_000) =>
  z
    .string()
    .regex(/^\d+$/, "请输入整数")
    .refine((value) => Number(value) >= min && Number(value) <= max, `请输入 ${min}～${max} 的整数`);
const registryURL = required.refine((value) => {
  try {
    const url = new URL(value);
    return (
      url.protocol === "https:" &&
      !url.username &&
      !url.password &&
      !url.search &&
      !url.hash &&
      (url.pathname === "/" || !url.pathname)
    );
  } catch {
    return false;
  }
}, "使用 HTTPS 根地址，不包含账号、路径、查询或片段");
const registryFields = (registry?: RegistryConnection): FieldDefinition[] => [
  { name: "name", label: "仓库连接名称", value: registry?.name, required: true, schema: required.max(100) },
  {
    name: "url",
    label: "Registry HTTPS 地址",
    value: registry?.url,
    required: true,
    placeholder: "https://registry.example.com",
    schema: registryURL,
    hint: "不包含 repository 路径。",
  },
  {
    name: "repositoryPrefix",
    label: "仓库命名空间 / 前缀",
    value: registry?.repositoryPrefix,
    schema: z.string().max(200),
    hint: "小写 repository 路径；每个应用的镜像路径按不可变 ID 自动生成。",
  },
];

export function NodesPage() {
  const { cursor, onPage } = useCursor();
  const query = useRPC(InventoryService.method.listNodes, { limit: 24, cursor });
  const [editing, setEditing] = useState<ExecutionNode | "new">();
  const client = useQueryClient();
  const [registration, setRegistration] = useState("");

  return (
    <div className="stack">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h2 className="text-lg font-semibold">执行节点</h2>
          <p className="mt-1 text-sm text-muted-foreground">
            登记资产与通过资格检查是分开的步骤；构建、运行、入口与采集能力按 worker 实测分别呈现。
          </p>
        </div>
        <Button size="sm" onClick={() => setEditing("new")}>
          <Plus />
          登记节点
        </Button>
      </div>

      {registration && (
        <SecretOnce title="节点注册令牌（仅一次展示）" value={registration} onDismiss={() => setRegistration("")} />
      )}

      <Dialog open={!!editing} onOpenChange={(open) => !open && setEditing(undefined)}>
        <DialogContent className="max-h-[90dvh] w-[calc(100%-2rem)] overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{editing === "new" ? "登记执行节点" : `编辑节点 · ${editing?.name}`}</DialogTitle>
            <DialogDescription>
              {editing === "new"
                ? "使用与实际 worker 一致的稳定身份标识；登记本身不自动安装 worker。"
                : "停用与重新启用需通过节点注册管理操作执行。"}
            </DialogDescription>
          </DialogHeader>
          {editing && (
            <div className="space-y-4">
              <DataForm
                key={editing === "new" ? "new" : `${editing.id}:${editing.revision}`}
                disabled={editing !== "new" && editing.status === "DISABLED"}
                toastSuccess={editing === "new" ? "已登记执行节点" : "已保存节点设置"}
                fields={[
                  { name: "name", label: "节点名称", value: editing === "new" ? "" : editing.name, required: true, schema: required.max(100) },
                  ...(editing === "new"
                    ? [{ name: "workerId", label: "Worker 身份标识", required: true, schema: required }]
                    : [
                        {
                          name: "status",
                          label: "调度状态",
                          value: editing.status,
                          required: true,
                          options: [
                            { value: "ACTIVE", label: "接收任务" },
                            { value: "DRAINING", label: "排空（不接新任务）" },
                          ],
                          schema: required,
                        },
                      ]),
                  {
                    name: "capacity",
                    label: "任务容量",
                    type: "number",
                    required: true,
                    value: editing === "new" ? "1" : String(editing.capacity),
                    schema: integer(1, 1000),
                  },
                ]}
                submitLabel={editing === "new" ? "登记节点" : "保存节点设置"}
                onSubmit={async (value) => {
                  if (editing === "new") {
                    await platform.inventory.createNode({
                      name: value.name,
                      workerId: value.workerId,
                      capacity: Number(value.capacity),
                    });
                  } else {
                    await platform.inventory.updateNode({
                      nodeId: editing.id,
                      name: value.name,
                      status: value.status,
                      capacity: Number(value.capacity),
                      expectedRevision: editing.revision,
                    });
                  }
                  setEditing(undefined);
                  await invalidateMethods(client, ["ListNodes", "ListRegistries", "GetNode", "GetRegistry", "ResolveExecution"]);
                }}
              />
              {editing !== "new" && (
                <p className="text-xs text-muted-foreground">
                  Worker ID：<CopyableValue value={editing.workerId} label="Worker ID" truncate={false} />
                </p>
              )}
            </div>
          )}
        </DialogContent>
      </Dialog>

      <QueryState query={query} fallback={<TableSkeleton rows={3} cols={4} />}>
        {query.data?.nodes.length ? (
          <>
            <DataTable
              label="实例执行节点"
              rows={query.data.nodes}
              columns={[
                {
                  id: "node",
                  title: "节点 / 架构",
                  cell: (node) => (
                    <div className="space-y-1">
                      <p className="font-medium">{node.name}</p>
                      <CopyableValue value={node.workerId} label="Worker ID" head={12} tail={4} />
                      <p className="text-xs text-muted-foreground">
                        {node.os && node.arch ? `${node.os}/${node.arch}` : "尚未上报系统信息"} · 容量 {node.capacity}
                      </p>
                    </div>
                  ),
                },
                {
                  id: "status",
                  title: "状态 / 心跳",
                  cell: (node) => (
                    <div className="space-y-1.5">
                      <StatusFromMeta meta={nodeStatusMeta(node.status)} />
                      <p className="text-xs text-muted-foreground">
                        最近心跳：<RelativeTime value={node.lastSeen} fallback="尚未连接" />
                      </p>
                    </div>
                  ),
                },
                {
                  id: "ready",
                  title: "实测资格",
                  cell: (node) => (
                    <div className="max-w-sm space-y-1.5">
                      <div className="flex flex-wrap gap-1.5">
                        {(
                          [
                            ["构建", node.buildReady],
                            ["运行", node.runtimeReady],
                            ["入口", node.ingressReady],
                            ["采集", node.metricsReady],
                          ] as const
                        ).map(([label, ready]) => (
                          <StatusBadge key={label} label={label} tone={ready ? "success" : "neutral"} />
                        ))}
                      </div>
                      {node.readinessReason && (
                        <p className="text-xs text-muted-foreground">{node.readinessReason}</p>
                      )}
                    </div>
                  ),
                },
                {
                  id: "edit",
                  title: "管理",
                  cell: (node) => (
                    <div className="flex flex-wrap gap-2">
                      <Button variant="outline" size="sm" onClick={() => setEditing(node)}>
                        编辑
                      </Button>
                      <ConfirmAction
                        label="注册令牌"
                        disabled={node.status === "DISABLED"}
                        title={`为 ${node.name} 创建注册令牌`}
                        description={`为 ${node.name} 创建短期一次性注册令牌。令牌仅用于注册该节点，不代表节点已通过资格检查。`}
                        onConfirm={async () => {
                          const result = await platform.enrollment.createNodeRegistration({ nodeId: node.id });
                          if (!result.token) throw new Error("服务端未返回注册令牌");
                          setRegistration(result.token);
                        }}
                      />
                      <ConfirmAction
                        label={node.status === "DISABLED" ? "启用" : "停用"}
                        destructive={node.status !== "DISABLED"}
                        successToast={node.status === "DISABLED" ? `已重新启用节点「${node.name}」` : `已停用节点「${node.name}」`}
                        description={
                          node.status === "DISABLED"
                            ? "重新启用后必须重新注册并通过资格检查，旧证书不会自动恢复。"
                            : "停用会收回此节点连接和执行能力，不冒称现有工作负载已停止。请确认业务影响。"
                        }
                        onConfirm={async () => {
                          if (node.status === "DISABLED") {
                            await platform.enrollment.enableExecutionNode({ nodeId: node.id });
                          } else {
                            await platform.enrollment.disableExecutionNode({ nodeId: node.id });
                          }
                          await invalidateMethods(client, ["ListNodes", "GetNode", "ResolveExecution"]);
                        }}
                      />
                    </div>
                  ),
                },
              ]}
            />
            <Pager cursor={cursor} nextCursor={query.data.nextCursor} onPage={onPage} />
          </>
        ) : (
          <Empty
            icon={<Server className="size-5" />}
            title="尚未登记节点"
            description="登记实际 worker 的稳定身份，随后通过注册令牌连接并完成资格检查。"
          >
            <Button size="sm" onClick={() => setEditing("new")}>
              <Plus />
              登记节点
            </Button>
          </Empty>
        )}
      </QueryState>

      <ClusterMachines />

      <DangerSection
        title="撤销 Worker 证书"
        description="仅撤销指定证书序列号，不删除节点资产；此操作不可恢复，请核对序列号后提交。"
      >
        <div className="max-w-lg">
          <DataForm
            fields={[
              { name: "serial", label: "证书序列号", required: true, schema: required },
              { name: "confirmation", label: "再次输入证书序列号确认", required: true, schema: required },
            ]}
            submitLabel="撤销指定证书"
            toastSuccess="指定证书已撤销"
            successMessage="指定证书已撤销。"
            onSubmit={async (value) => {
              if (value.serial !== value.confirmation) throw new Error("两次输入的证书序列号不一致。");
              await platform.enrollment.revokeWorkerCertificate({ serial: value.serial });
              await invalidateMethods(client, ["ListNodes", "GetNode", "ResolveExecution"]);
            }}
          />
        </div>
      </DangerSection>
    </div>
  );
}

export function RegistriesPage() {
  const { cursor, onPage } = useCursor();
  const query = useRPC(InventoryService.method.listRegistries, { limit: 24, cursor });
  const [editing, setEditing] = useState<RegistryConnection | "new">();
  const [replace, setReplace] = useState(false);
  const client = useQueryClient();
  const [verifying, setVerifying] = useState<RegistryConnection>();

  return (
    <div className="stack">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h2 className="text-lg font-semibold">输出镜像仓库</h2>
          <p className="mt-1 text-sm text-muted-foreground">
            仓库连接与凭据仅由全局管理员维护；新建或修改后需真实验证推送/读取连接。
          </p>
        </div>
        <Button
          size="sm"
          onClick={() => {
            setVerifying(undefined);
            setEditing("new");
            setReplace(true);
          }}
        >
          <Plus />
          添加仓库
        </Button>
      </div>

      <Dialog open={!!editing} onOpenChange={(open) => !open && setEditing(undefined)}>
        <DialogContent className="max-h-[90dvh] w-[calc(100%-2rem)] overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{editing === "new" ? "添加输出仓库" : `编辑仓库 · ${editing?.name}`}</DialogTitle>
            <DialogDescription>连接凭据只写不回显；保存后请点击「验证连接」确认可用性。</DialogDescription>
          </DialogHeader>
          {editing && (
            <div className="space-y-4">
              {editing !== "new" && (
                <div className="flex items-center justify-between gap-3 rounded-md border bg-surface-subtle/60 px-3 py-2.5 text-sm">
                  <Label htmlFor="registry-replace-cred" className="cursor-pointer font-normal">
                    替换仓库凭据（未开启则保留原凭据）
                  </Label>
                  <Switch id="registry-replace-cred" checked={replace} onCheckedChange={setReplace} />
                </div>
              )}
              <DataForm
                key={`${editing === "new" ? "new" : `${editing.id}:${editing.revision}`}:${replace}`}
                toastSuccess={editing === "new" ? "已添加仓库连接" : "已保存仓库设置"}
                fields={[
                  ...registryFields(editing === "new" ? undefined : editing),
                  ...(editing === "new"
                    ? []
                    : [
                        {
                          name: "status",
                          label: "连接状态",
                          value: editing.status,
                          options: [
                            { value: "ACTIVE", label: "启用" },
                            { value: "DISABLED", label: "停用" },
                          ],
                          schema: required,
                        },
                      ]),
                  ...(replace
                    ? [
                        { name: "username", label: "仓库用户名", schema: z.string().max(256) },
                        {
                          name: "password",
                          label: "仓库密码 / 访问令牌",
                          type: "password",
                          schema: z.string().max(65536),
                          hint: "只替换不回显。账号与密码同时提交，留空表示清空认证。",
                        },
                      ]
                    : []),
                ]}
                submitLabel={editing === "new" ? "添加仓库连接" : "保存仓库设置"}
                onSubmit={async (value) => {
                  if (editing === "new") {
                    await platform.inventory.createRegistry({
                      name: value.name,
                      url: value.url,
                      repositoryPrefix: value.repositoryPrefix,
                      username: value.username ?? "",
                      password: value.password ?? "",
                    });
                  } else {
                    await platform.inventory.updateRegistry({
                      registryId: editing.id,
                      name: value.name,
                      url: value.url,
                      repositoryPrefix: value.repositoryPrefix,
                      status: value.status,
                      expectedRevision: editing.revision,
                      ...(replace ? { username: value.username, password: value.password } : {}),
                    });
                  }
                  setEditing(undefined);
                  await invalidateMethods(client, ["ListNodes", "ListRegistries", "GetNode", "GetRegistry", "ResolveExecution"]);
                }}
              />
            </div>
          )}
        </DialogContent>
      </Dialog>

      <Dialog open={!!verifying} onOpenChange={(open) => !open && setVerifying(undefined)}>
        <DialogContent className="max-h-[90dvh] w-[calc(100%-2rem)] overflow-y-auto">
          <DialogHeader>
            <DialogTitle>验证仓库连接 · {verifying?.name}</DialogTitle>
            <DialogDescription>检查当前配置对远端 Registry 的 HTTPS 连接与认证有效性。</DialogDescription>
          </DialogHeader>
          {verifying && <RegistryVerification key={`${verifying.id}:${verifying.revision}`} registry={verifying} />}
        </DialogContent>
      </Dialog>

      <QueryState query={query} fallback={<TableSkeleton rows={3} cols={4} />}>
        {query.data?.registries.length ? (
          <>
            <DataTable
              label="实例输出仓库"
              rows={query.data.registries}
              columns={[
                {
                  id: "name",
                  title: "仓库",
                  cell: (registry) => (
                    <div className="space-y-0.5">
                      <p className="font-medium">{registry.name}</p>
                      <code className="block text-xs text-muted-foreground">{registry.url}</code>
                      <p className="text-xs text-muted-foreground">前缀：{registry.repositoryPrefix || "（根）"}</p>
                    </div>
                  ),
                },
                {
                  id: "status",
                  title: "状态",
                  cell: (registry) => <StatusFromMeta meta={activeStatusMeta(registry.status)} />,
                },
                {
                  id: "credential",
                  title: "凭据 / 验证",
                  cell: (registry) => (
                    <div className="space-y-1 text-xs">
                      <p>{registry.credentialConfigured ? `凭据已配置 v${registry.credentialVersion}` : "未配置认证凭据"}</p>
                      {registry.verifiedAt ? (
                        <StatusBadge label="已验证" tone="success" />
                      ) : (
                        <StatusBadge label="待验证" tone="warning" />
                      )}
                    </div>
                  ),
                },
                {
                  id: "edit",
                  title: "管理",
                  cell: (registry) => (
                    <div className="flex flex-wrap gap-2">
                      <Button
                        variant="outline"
                        size="sm"
                        onClick={() => {
                          setVerifying(undefined);
                          setEditing(registry);
                          setReplace(false);
                        }}
                      >
                        编辑
                      </Button>
                      <Button
                        variant="outline"
                        size="sm"
                        disabled={registry.status !== "ACTIVE"}
                        onClick={() => {
                          setEditing(undefined);
                          setVerifying(registry);
                        }}
                      >
                        验证连接
                      </Button>
                    </div>
                  ),
                },
              ]}
            />
            <Pager cursor={cursor} nextCursor={query.data.nextCursor} onPage={onPage} />
          </>
        ) : (
          <Empty
            icon={<Container className="size-5" />}
            title="尚未配置输出仓库"
            description="添加真实 Registry 连接并验证认证，作为应用构建镜像的统一输出位置。"
          >
            <Button
              size="sm"
              onClick={() => {
                setEditing("new");
                setReplace(true);
              }}
            >
              <Plus />
              添加仓库
            </Button>
          </Empty>
        )}
      </QueryState>
    </div>
  );
}

function RegistryVerification({ registry }: { registry: RegistryConnection }) {
  const client = useQueryClient();
  const [result, setResult] = useState<VerifyRegistryResponse>();
  return (
    <div className="space-y-4">
      <DataForm
        fields={[
          {
            name: "reference",
            label: "读取验证引用（选填）",
            schema: z.string().trim().max(1024),
            hint: "可填写此仓库中的镜像引用以一并验证读取；留空时检查 HTTPS 连接和认证。",
          },
        ]}
        submitLabel="开始验证"
        onSubmit={async (values) => {
          setResult(undefined);
          const response = await platform.inventory.verifyRegistry({
            registryId: registry.id,
            expectedRevision: registry.revision,
            readReference: values.reference,
          });
          setResult(response);
          await invalidateMethods(client, ["ListRegistries", "GetRegistry", "ResolveExecution", "ListAuditEvents"]);
        }}
      />
      {result && (
        <Notice tone={result.ok ? "success" : "error"}>
          {result.ok
            ? result.readVerified
              ? "仓库连接、认证及镜像读取均已通过。"
              : "仓库连接和认证已通过。"
            : result.message || "仓库验证失败，请检查地址、认证凭据和镜像引用。"}
        </Notice>
      )}
    </div>
  );
}

function isNotFound(error: unknown) {
  return error instanceof ConnectError && error.code === Code.NotFound;
}

export function PolicyPage() {
  const query = useRPC(InventoryService.method.getExecutionPolicy, {});
  if (query.isPending) return <Loading />;
  if (query.error && !isNotFound(query.error)) return <QueryState query={query}>{null}</QueryState>;
  return <PolicyEditor key={query.data?.policy?.revision.toString() ?? "new"} policy={query.data?.policy} />;
}

function PolicyEditor({ policy }: { policy?: ExecutionPolicy }) {
  const client = useQueryClient();
  const [autoRecovery, setAutoRecovery] = useState(policy?.autoRecoveryEnabled ?? false);
  const nodes = useRPC(InventoryService.method.listNodes, { limit: 100, cursor: "" });
  const registries = useRPC(InventoryService.method.listRegistries, { limit: 100, cursor: "" });
  const [selectedBuild, setSelectedBuild] = useState(policy?.buildNodeId ?? "");
  const [selectedRuntime, setSelectedRuntime] = useState(policy?.runtimeNodeId ?? "");
  const [selectedRegistry, setSelectedRegistry] = useState(policy?.registryId ?? "");

  const nodeList = nodes.data?.nodes ?? [];
  const registryList = registries.data?.registries ?? [];

  return (
    <div className="stack max-w-3xl">
      <div>
        <h2 className="text-lg font-semibold">平台执行策略</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          {policy
            ? `当前策略 v${policy.revision}。统一控制构建节点、首次运行节点、输出仓库与资源默认配额；保存产生新版本，不迁移已部署应用。`
            : "实例尚未配置执行策略，请选择执行节点、输出仓库并设置资源默认值。"}
        </p>
      </div>

      <section className="section space-y-6">
        <div className="grid gap-4 sm:grid-cols-2">
          <div className="space-y-1.5">
            <Label htmlFor="policy-build-node">构建节点</Label>
            <Select value={selectedBuild} onValueChange={setSelectedBuild}>
              <SelectTrigger id="policy-build-node">
                <SelectValue placeholder="选择构建节点" />
              </SelectTrigger>
              <SelectContent>
                {nodeList.map((node) => (
                  <SelectItem key={node.id} value={node.id}>
                    {node.name}（{nodeStatusMeta(node.status).label}）
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="policy-runtime-node">首次运行节点</Label>
            <Select value={selectedRuntime} onValueChange={setSelectedRuntime}>
              <SelectTrigger id="policy-runtime-node">
                <SelectValue placeholder="选择运行节点" />
              </SelectTrigger>
              <SelectContent>
                {nodeList.map((node) => (
                  <SelectItem key={node.id} value={node.id}>
                    {node.name}（{nodeStatusMeta(node.status).label}）
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="space-y-1.5 sm:col-span-2">
            <Label htmlFor="policy-registry">输出仓库</Label>
            <Select value={selectedRegistry} onValueChange={setSelectedRegistry}>
              <SelectTrigger id="policy-registry">
                <SelectValue placeholder="选择输出镜像仓库" />
              </SelectTrigger>
              <SelectContent>
                {registryList.map((registry) => (
                  <SelectItem key={registry.id} value={registry.id}>
                    {registry.name}（{activeStatusMeta(registry.status).label}）
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>

        <DataForm
          toastSuccess="平台执行策略已保存"
          fields={[
            {
              name: "repositoryPrefix",
              label: "平台仓库前缀",
              value: policy?.repositoryPrefix,
              schema: z.string().max(200),
              hint: "规范小写 repository 路径，可为空；应用镜像路径按不可变 ID 自动生成。",
            },
            {
              name: "baseDomain",
              label: "平台默认根域名",
              value: policy?.baseDomain,
              placeholder: "例如 apps.example.com",
              hint: "仅 DNS 根域名，不含协议；需与控制台分属不同可注册域名。",
            },
            { name: "defaultCPU", label: "默认 CPU（毫核）", type: "number", required: true, value: policy?.resourceDefault?.cpuMillis.toString() ?? "", schema: integer() },
            { name: "defaultMemory", label: "默认内存（MiB）", type: "number", required: true, value: policy?.resourceDefault?.memoryMib.toString() ?? "", schema: integer(1, 1_048_576) },
            { name: "limitCPU", label: "CPU 上限（毫核）", type: "number", required: true, value: policy?.resourceLimits?.cpuMillis.toString() ?? "", schema: integer() },
            { name: "limitMemory", label: "内存上限（MiB）", type: "number", required: true, value: policy?.resourceLimits?.memoryMib.toString() ?? "", schema: integer(1, 1_048_576) },
          ]}
          submitLabel="保存平台策略"
          onSubmit={async (value) => {
            if (!selectedBuild || !selectedRuntime || !selectedRegistry) {
              throw new Error("请选择构建节点、首次运行节点和输出仓库。");
            }
            if (Number(value.defaultCPU) > Number(value.limitCPU) || Number(value.defaultMemory) > Number(value.limitMemory)) {
              throw new Error("默认资源不能超过资源上限。");
            }
            await platform.inventory.saveExecutionPolicy({
              buildNodeId: selectedBuild,
              runtimeNodeId: selectedRuntime,
              registryId: selectedRegistry,
              repositoryPrefix: value.repositoryPrefix,
              baseDomain: value.baseDomain,
              resourceDefault: { cpuMillis: BigInt(value.defaultCPU), memoryMib: BigInt(value.defaultMemory) },
              resourceLimits: { cpuMillis: BigInt(value.limitCPU), memoryMib: BigInt(value.limitMemory) },
              autoRecoveryEnabled: autoRecovery,
              expectedRevision: policy?.revision ?? 0n,
            });
            await invalidateMethods(client, ["GetExecutionPolicy", "GetWorkspaceAllocation", "ResolveExecution"]);
          }}
        >
          <div className="flex items-center justify-between gap-4 rounded-lg border bg-surface-subtle/60 p-3.5 text-sm">
            <div className="min-w-0">
              <Label htmlFor="policy-auto-recovery" className="cursor-pointer font-medium">
                启用自动恢复策略
              </Label>
              <p className="mt-0.5 text-xs text-muted-foreground">
                此处仅保存策略标记，不表示恢复调度已执行。
              </p>
            </div>
            <Switch id="policy-auto-recovery" checked={autoRecovery} onCheckedChange={setAutoRecovery} />
          </div>
        </DataForm>
      </section>
    </div>
  );
}

export function AllocationsPage() {
  const [workspaceId, setWorkspaceId] = useState("");
  const spaces = useRPC(WorkspaceService.method.listWorkspaces, { limit: 100, cursor: "" });
  const allocation = useRPC(InventoryService.method.getWorkspaceAllocation, { workspaceId }, { enabled: !!workspaceId });

  return (
    <div className="stack max-w-3xl">
      <div>
        <h2 className="text-lg font-semibold">工作空间资源分配</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          限定每个工作空间可用的执行节点与配额上限；空间管理员不可修改基础设施分配。
        </p>
      </div>
      <section className="section space-y-2">
        <Label htmlFor="alloc-workspace">选择工作空间</Label>
        <QueryState query={spaces}>
          <Select value={workspaceId} onValueChange={setWorkspaceId}>
            <SelectTrigger id="alloc-workspace">
              <SelectValue placeholder="选择一个工作空间以配置配额" />
            </SelectTrigger>
            <SelectContent>
              {(spaces.data?.workspaces ?? []).map((space) => (
                <SelectItem key={space.id} value={space.id}>
                  {space.name}（{space.slug}）
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </QueryState>
      </section>
      {workspaceId &&
        (allocation.isPending ? (
          <Loading />
        ) : allocation.error && !isNotFound(allocation.error) ? (
          <QueryState query={allocation}>{null}</QueryState>
        ) : (
          <AllocationEditor
            key={`${workspaceId}:${allocation.data?.allocation?.revision ?? 0n}`}
            workspaceId={workspaceId}
            allocation={allocation.data?.allocation}
          />
        ))}
    </div>
  );
}

function AllocationEditor({ workspaceId, allocation }: { workspaceId: string; allocation?: WorkspaceAllocation }) {
  const [selected, setSelected] = useState(allocation?.allowedNodeIds ?? []);
  const client = useQueryClient();
  const nodes = useRPC(InventoryService.method.listNodes, { limit: 100, cursor: "" });

  return (
    <section className="section space-y-5">
      <div>
        <h3 className="section-title">{allocation ? `资源分配 v${allocation.revision}` : "首次配置资源分配"}</h3>
        <p className="mt-1 text-xs text-muted-foreground">所有配额均为明确上限，不自动使用前端默认值模拟已有配置。</p>
      </div>
      <DataForm
        toastSuccess="工作空间资源分配已保存"
        fields={[
          { name: "maxApplications", label: "最大应用数量", type: "number", required: true, value: allocation?.maxApplications.toString(), schema: integer() },
          { name: "buildConcurrency", label: "构建并发数", type: "number", required: true, value: allocation?.buildConcurrency.toString(), schema: integer() },
          { name: "cpu", label: "CPU 配额（毫核）", type: "number", required: true, value: allocation?.cpuMillis.toString(), schema: integer() },
          { name: "memory", label: "内存配额（MiB）", type: "number", required: true, value: allocation?.memoryMib.toString(), schema: integer(1, 1_048_576) },
        ]}
        submitLabel="保存资源分配"
        onSubmit={async (value) => {
          if (!selected.length || selected.length > 100) throw new Error("请选择 1～100 个允许节点。");
          await platform.inventory.setWorkspaceAllocation({
            workspaceId,
            allowedNodeIds: selected,
            maxApplications: Number(value.maxApplications),
            buildConcurrency: Number(value.buildConcurrency),
            cpuMillis: BigInt(value.cpu),
            memoryMib: BigInt(value.memory),
            expectedRevision: allocation?.revision ?? 0n,
          });
          await invalidateMethods(client, ["GetExecutionPolicy", "GetWorkspaceAllocation", "ResolveExecution"]);
        }}
      >
        <fieldset className="space-y-2.5">
          <div className="flex items-center justify-between gap-2">
            <legend className="text-sm font-medium">允许使用的执行节点（已选 {selected.length} 个）</legend>
            {selected.length > 0 && (
              <Button type="button" size="sm" variant="ghost" onClick={() => setSelected([])}>
                清空选择
              </Button>
            )}
          </div>
          <QueryState query={nodes}>
            <div className="grid gap-2 sm:grid-cols-2">
              {nodes.data?.nodes.map((node) => {
                const isSelected = selected.includes(node.id);
                return (
                  <label
                    key={node.id}
                    className={`flex cursor-pointer items-center justify-between gap-3 rounded-md border px-3.5 py-2.5 transition-colors ${
                      isSelected
                        ? "border-primary/40 bg-accent/50"
                        : "border-border bg-card hover:border-border-strong hover:bg-surface-subtle/60"
                    }`}
                  >
                    <span className="flex min-w-0 items-center gap-2.5">
                      <Checkbox
                        checked={isSelected}
                        onChange={(event) =>
                          setSelected((items) =>
                            event.target.checked ? [...items, node.id] : items.filter((id) => id !== node.id),
                          )
                        }
                      />
                      <span className="truncate text-sm font-medium">{node.name}</span>
                    </span>
                    <StatusFromMeta meta={nodeStatusMeta(node.status)} />
                  </label>
                );
              })}
            </div>
          </QueryState>
        </fieldset>
      </DataForm>
    </section>
  );
}
