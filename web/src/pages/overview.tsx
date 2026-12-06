import { Link, useParams } from "@tanstack/react-router";
import { Activity, ArrowRight, Hammer, Rocket, SlidersHorizontal, Terminal, UploadCloud } from "lucide-react";
import { BuildService } from "../gen/platform/v1/build_pb";
import { DeploymentService } from "../gen/platform/v1/deployment_pb";
import { useRPC } from "../lib/queries";
import { can } from "../lib/platform";
import {
  activeStatusMeta,
  buildStateMeta,
  deploymentActionLabel,
  deploymentStateMeta,
  runtimeStateMeta,
  runtimeTypeLabel,
} from "../lib/status";
import { useApplication } from "./workspaces";
import { buildMethodName, buildMethodOf, buildStage } from "./builds";
import { Notice, QueryState } from "../components/console-kit";
import { CopyButton, CopyableValue } from "../components/copyable-value";
import { RelativeTime } from "../components/relative-time";
import { HelpTip, StatusFromMeta } from "../components/status-badge";
import { Button } from "../components/ui/button";
import { Badge } from "../components/ui/badge";

export function ApplicationOverview() {
  const app = useApplication();
  const { workspaceSlug } = useParams({ strict: false }) as { workspaceSlug: string };
  const params = { workspaceSlug, applicationSlug: app.name };
  const builds = useRPC(
    BuildService.method.listBuilds,
    { workspaceId: app.workspaceId, applicationId: app.id, limit: 1 },
    { enabled: can(app, "build:read"), refetchInterval: 5000 },
  );
  const releases = useRPC(
    DeploymentService.method.listDeployments,
    { workspaceId: app.workspaceId, applicationId: app.id, limit: 1 },
    { enabled: can(app, "deployment:read"), refetchInterval: 5000 },
  );
  const runtime = useRPC(
    DeploymentService.method.getRuntimeStatus,
    { workspaceId: app.workspaceId, applicationId: app.id },
    { enabled: can(app, "runtime:read"), refetchInterval: 5000 },
  );

  const latestBuild = builds.data?.builds[0];
  const latestRelease = releases.data?.deployments[0];
  const status = runtime.data?.status;
  const summary = app.summary;
  const hasPendingConfig =
    !!summary &&
    summary.servingConfigRevision > 0n &&
    summary.latestConfigRevision > summary.servingConfigRevision;
  const isDeployed = !!status?.servingReleaseId || (status?.observedState && status.observedState !== "NOT_DEPLOYED");
  const cliUse = `yumme use ${workspaceSlug}/${app.name}`;

  return (
    <div className="stack">
      {hasPendingConfig && (
        <Notice tone="warning">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span>
              存在已保存但尚未部署的运行配置更改（当前生效 v{summary.servingConfigRevision.toString()} → 最新保存 v
              {summary.latestConfigRevision.toString()}）。
            </span>
            <div className="flex flex-wrap gap-2">
              <Button variant="outline" size="sm" asChild>
                <Link to="/w/$workspaceSlug/apps/$applicationSlug/deployments/runtime-config" params={params}>
                  查看差异
                </Link>
              </Button>
              {can(app, "deployment:write") && (
                <Button size="sm" asChild>
                  <Link
                    to="/w/$workspaceSlug/apps/$applicationSlug/deployments"
                    params={params}
                    search={{ deploy: "1" } as never}
                  >
                    立即部署
                  </Link>
                </Button>
              )}
            </div>
          </div>
        </Notice>
      )}

      {/* 三栏等高独立实证卡片：保留“构建成功 / 发布结果 / 运行健康彼此独立”的产品原则，用 ? Tooltip 替代文字墙 */}
      <div className="grid items-stretch gap-4 lg:grid-cols-3">
        <section className="section flex flex-col justify-between gap-4">
          <div className="space-y-3">
            <div className="flex items-center justify-between gap-2">
              <h2 className="section-title">最近构建</h2>
              <HelpTip content="构建成功仅代表镜像产物完成独立校验，不代表已发布或线上健康。" />
            </div>
            {can(app, "build:read") ? (
              <QueryState query={builds}>
                {latestBuild ? (
                  <div className="space-y-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <StatusFromMeta meta={buildStateMeta(latestBuild.state)} />
                      <Badge variant="outline">{buildMethodName(buildMethodOf(latestBuild.config))}</Badge>
                    </div>
                    <p className="text-xs text-muted-foreground">
                      {latestBuild.errorCode || buildStage(latestBuild.stage) || latestBuild.queueReason || "已记录构建结果"} ·{" "}
                      <RelativeTime value={latestBuild.createdAt} />
                    </p>
                    <CopyableValue value={latestBuild.id} label="构建 ID" head={10} tail={4} />
                  </div>
                ) : (
                  <p className="text-sm text-muted-foreground">尚无构建记录。</p>
                )}
              </QueryState>
            ) : (
              <p className="text-sm text-muted-foreground">无构建查看权限。</p>
            )}
          </div>
          {can(app, "build:read") && (
            <div className="border-t pt-3">
              <Link
                className="text-link inline-flex items-center gap-1 text-xs font-medium"
                to={
                  latestBuild
                    ? "/w/$workspaceSlug/apps/$applicationSlug/builds/$buildId"
                    : "/w/$workspaceSlug/apps/$applicationSlug/builds"
                }
                params={latestBuild ? { ...params, buildId: latestBuild.id } : (params as never)}
              >
                {latestBuild ? "查看构建详情" : "前往构建"}
                <ArrowRight className="size-3.5" />
              </Link>
            </div>
          )}
        </section>

        <section className="section flex flex-col justify-between gap-4">
          <div className="space-y-3">
            <div className="flex items-center justify-between gap-2">
              <h2 className="section-title">最近发布</h2>
              <HelpTip content="发布操作描述一次部署、回滚或启停变更的执行结果，旧版本在新发布失败时可继续提供服务。" />
            </div>
            {can(app, "deployment:read") ? (
              <QueryState query={releases}>
                {latestRelease ? (
                  <div className="space-y-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <StatusFromMeta meta={deploymentStateMeta(latestRelease.operation?.state)} />
                      <Badge variant="outline">{deploymentActionLabel(latestRelease.operation?.action)}</Badge>
                    </div>
                    <p className="text-xs text-muted-foreground tabular-nums">
                      运行配置 v{latestRelease.release?.runtimeConfigRevision?.toString() ?? "—"} ·{" "}
                      <RelativeTime value={latestRelease.operation?.createdAt} />
                    </p>
                    {latestRelease.release?.id && (
                      <CopyableValue value={latestRelease.release.id} label="Release ID" head={10} tail={4} />
                    )}
                  </div>
                ) : (
                  <p className="text-sm text-muted-foreground">尚无发布操作。</p>
                )}
              </QueryState>
            ) : (
              <p className="text-sm text-muted-foreground">无发布查看权限。</p>
            )}
          </div>
          {can(app, "deployment:read") && (
            <div className="border-t pt-3">
              <Link
                className="text-link inline-flex items-center gap-1 text-xs font-medium"
                to="/w/$workspaceSlug/apps/$applicationSlug/deployments/releases"
                params={params}
              >
                查看发布记录
                <ArrowRight className="size-3.5" />
              </Link>
            </div>
          )}
        </section>

        <section className="section flex flex-col justify-between gap-4">
          <div className="space-y-3">
            <div className="flex items-center justify-between gap-2">
              <h2 className="section-title">运行观察</h2>
              <HelpTip content="来自 worker 上报的实时运行事实；状态未知或失联不等于停止或健康。" />
            </div>
            {can(app, "runtime:read") ? (
              <QueryState query={runtime}>
                {status ? (
                  <div className="space-y-2">
                    <StatusFromMeta meta={runtimeStateMeta(status.observedState)} />
                    <p className="text-xs text-muted-foreground">
                      采集于 <RelativeTime value={status.lastObservedAt} fallback="尚无样本" />
                    </p>
                    <p className="text-xs text-muted-foreground">
                      服务版本：
                      {status.servingReleaseId ? (
                        <CopyableValue value={status.servingReleaseId} label="服务版本 ID" head={10} tail={4} />
                      ) : (
                        <span>无已确认版本</span>
                      )}
                    </p>
                    {status.generation !== status.observedGeneration && (
                      <p className="text-xs text-warning">观察代次尚未追上最新意图。</p>
                    )}
                  </div>
                ) : (
                  <p className="text-sm text-muted-foreground">服务端未返回运行观察。</p>
                )}
              </QueryState>
            ) : (
              <p className="text-sm text-muted-foreground">无运行查看权限。</p>
            )}
          </div>
          {can(app, "runtime:read") && (
            <div className="border-t pt-3">
              <Link
                className="text-link inline-flex items-center gap-1 text-xs font-medium"
                to="/w/$workspaceSlug/apps/$applicationSlug/deployments"
                params={params}
              >
                查看日志与监控
                <ArrowRight className="size-3.5" />
              </Link>
            </div>
          )}
        </section>
      </div>

      {/* 底部双栏：左 2/3 快速交付/观测引导，右 1/3 应用元信息 */}
      <div className="grid items-start gap-4 lg:grid-cols-3">
        <section className="section space-y-4 lg:col-span-2">
          <div className="flex items-center justify-between gap-2">
            <h2 className="section-title">{isDeployed ? "快速操作与运行观测" : "快速上手：把源码部署到此应用"}</h2>
            {!isDeployed && <Badge variant="secondary">冷启动引导</Badge>}
          </div>

          {!isDeployed ? (
            <div className="space-y-4">
              <p className="text-sm text-muted-foreground">
                推荐使用 CLI 从本地代码目录一键打包构建并部署，也可以直接在控制台上传源码压缩包。
              </p>
              <div className="space-y-2 rounded-lg border bg-surface-subtle/60 p-3.5">
                <div className="flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
                  <Terminal className="size-3.5" aria-hidden="true" />
                  命令行快速部署
                </div>
                <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border bg-card px-3 py-2">
                  <code className="break-all text-xs">{cliUse}</code>
                  <CopyButton value={cliUse} label="CLI 绑定命令" />
                </div>
                <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border bg-card px-3 py-2">
                  <code className="break-all text-xs">yumme deploy --dry-run &amp;&amp; yumme deploy</code>
                  <CopyButton value="yumme deploy --dry-run && yumme deploy" label="CLI 部署命令" />
                </div>
              </div>
              <div className="flex flex-wrap gap-2">
                {can(app, "config:read") && (
                  <Button variant="outline" size="sm" asChild>
                    <Link to="/w/$workspaceSlug/apps/$applicationSlug/deployments/runtime-config" params={params}>
                      <SlidersHorizontal className="size-3.5" />
                      检查运行配置
                    </Link>
                  </Button>
                )}
                {can(app, "source:upload") && (
                  <Button variant="outline" size="sm" asChild>
                    <Link to="/w/$workspaceSlug/apps/$applicationSlug/builds/source" params={params}>
                      <UploadCloud className="size-3.5" />
                      网页上传源码
                    </Link>
                  </Button>
                )}
                {can(app, "build:write") && (
                  <Button size="sm" asChild>
                    <Link to="/w/$workspaceSlug/apps/$applicationSlug/builds/new" params={params}>
                      <Hammer className="size-3.5" />
                      创建构建
                    </Link>
                  </Button>
                )}
              </div>
            </div>
          ) : (
            <div className="grid gap-3 sm:grid-cols-3">
              <Link
                to="/w/$workspaceSlug/apps/$applicationSlug/deployments"
                params={params}
                className="group rounded-lg border bg-surface-subtle/40 p-4 transition-colors hover:border-border-strong hover:bg-surface-subtle/80"
              >
                <Activity className="size-4 text-muted-foreground group-hover:text-foreground" />
                <p className="mt-2.5 text-sm font-medium">实时日志与监控</p>
                <p className="mt-1 text-xs text-muted-foreground">查看容器输出、CPU/内存趋势与启停控制</p>
              </Link>
              <Link
                to="/w/$workspaceSlug/apps/$applicationSlug/deployments/runtime-config"
                params={params}
                className="group rounded-lg border bg-surface-subtle/40 p-4 transition-colors hover:border-border-strong hover:bg-surface-subtle/80"
              >
                <SlidersHorizontal className="size-4 text-muted-foreground group-hover:text-foreground" />
                <p className="mt-2.5 text-sm font-medium">调整运行配置</p>
                <p className="mt-1 text-xs text-muted-foreground">维护端口、环境变量、域名、探针与资源限额</p>
              </Link>
              <Link
                to="/w/$workspaceSlug/apps/$applicationSlug/deployments/releases"
                params={params}
                className="group rounded-lg border bg-surface-subtle/40 p-4 transition-colors hover:border-border-strong hover:bg-surface-subtle/80"
              >
                <Rocket className="size-4 text-muted-foreground group-hover:text-foreground" />
                <p className="mt-2.5 text-sm font-medium">发布与历史回滚</p>
                <p className="mt-1 text-xs text-muted-foreground">核对冻结版本、镜像摘要或一键回滚历史版本</p>
              </Link>
            </div>
          )}
        </section>

        <section className="section space-y-4">
          <h2 className="section-title">应用资料</h2>
          <dl className="space-y-3 text-sm">
            <div className="flex items-center justify-between gap-3">
              <dt className="text-xs text-muted-foreground">应用 ID</dt>
              <dd>
                <CopyableValue value={app.id} label="应用 ID" truncate={false} />
              </dd>
            </div>
            <div className="flex items-center justify-between gap-3">
              <dt className="text-xs text-muted-foreground">资源状态</dt>
              <dd>
                <StatusFromMeta meta={activeStatusMeta(app.status)} />
              </dd>
            </div>
            <div className="flex items-center justify-between gap-3">
              <dt className="text-xs text-muted-foreground">服务方式</dt>
              <dd className="text-xs font-medium">{runtimeTypeLabel(summary?.runtimeType)}</dd>
            </div>
            <div className="flex items-center justify-between gap-3">
              <dt className="text-xs text-muted-foreground">创建时间</dt>
              <dd className="text-xs text-muted-foreground">
                <RelativeTime value={app.createdAt} />
              </dd>
            </div>
            <div className="flex items-center justify-between gap-3">
              <dt className="text-xs text-muted-foreground">资料版本</dt>
              <dd className="font-mono text-xs tabular-nums">v{app.revision.toString()}</dd>
            </div>
          </dl>
        </section>
      </div>
    </div>
  );
}
