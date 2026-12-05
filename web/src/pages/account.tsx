import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { z } from "zod";
import { IdentityService } from "../gen/platform/v1/identity_pb";
import { Button } from "../components/ui/button";
import { Badge } from "../components/ui/badge";
import { ConfirmAction, DataForm, DataTable, Empty, Heading, QueryState, SecretOnce, passwordSchema, required } from "../components/console-kit";
import { formatTime, platform } from "../lib/platform";
import { invalidateMethods, useRPC, useUser } from "../lib/queries";

export function AccountPage({ tokens = false }: { tokens?: boolean }) {
  const user = useUser(); const client = useQueryClient();
  return <div className="page"><Heading title="个人账户" description="账户与个人凭证独立于工作空间；只有你能管理自己的访问令牌。" /><nav className="tabs-nav" aria-label="个人账户导航"><Link to="/account" aria-current={!tokens ? "page" : undefined}>账户与安全</Link><Link to="/account/tokens" aria-current={tokens ? "page" : undefined}>个人访问令牌</Link><Link to="/account/connections">Agent 连接</Link></nav>{tokens ? <TokensPage /> : <div className="grid items-start gap-8 lg:grid-cols-[1fr_1fr]"><section className="section"><h2 className="section-title">账户资料</h2><p className="mb-6 text-sm text-muted-foreground">本地身份资料由实例管理，当前不支持修改用户名。</p><dl className="metadata"><div><dt>用户名</dt><dd>{user.username}</dd></div><div><dt>账户类型</dt><dd>{user.instanceAdmin ? "全局管理员" : "普通用户"}</dd></div><div><dt>账户 ID</dt><dd><code>{user.id}</code></dd></div><div><dt>状态</dt><dd>{user.status === "ACTIVE" ? "正常" : user.status}</dd></div></dl></section><section className="section"><h2 className="section-title">修改密码</h2><p className="mb-6 text-sm text-muted-foreground">成功后现有会话和个人访问令牌将失效，需要重新登录。</p><DataForm fields={[{ name: "oldPassword", label: "当前密码", type: "password", schema: required, autoComplete: "current-password" }, { name: "newPassword", label: "新密码", type: "password", schema: passwordSchema, hint: "12～128 个字节。", autoComplete: "new-password" }, { name: "confirm", label: "确认新密码", type: "password", schema: required, autoComplete: "new-password" }]} submitLabel="更新密码并重新登录" onSubmit={async (values) => { await platform.identity.changePassword(values); await client.cancelQueries(); client.clear(); window.location.assign("/login"); }} /></section></div>}</div>;
}
function TokensPage() {
  const tokens = useRPC(IdentityService.method.listAccessTokens, {});
  const client = useQueryClient(); const [creating, setCreating] = useState(false); const [secret, setSecret] = useState("");
  const refresh = () => invalidateMethods(client, ["ListAccessTokens"]);
  return <div className="stack"><div className="flex flex-wrap items-center justify-between gap-4"><div><h2 className="text-lg font-semibold">个人访问令牌</h2><p className="mt-1 text-sm text-muted-foreground">适用于 API、CLI 与远程 MCP（/mcp）。令牌权限实时等同于当前账户角色，不含改密码与个人凭证管理。</p></div><Button onClick={() => { setCreating(!creating); setSecret(""); }} variant={creating ? "outline" : "default"}><Plus />{creating ? "取消创建" : "创建令牌"}</Button></div>{secret && <SecretOnce value={secret} title="个人访问令牌已创建" onDismiss={() => setSecret("")} />}{creating && <TokenCreate onCreated={async (value) => { setSecret(value); setCreating(false); await refresh(); }} />}
  <QueryState query={tokens}>{tokens.data?.tokens.length ? <DataTable label="个人访问令牌" rows={tokens.data.tokens} columns={[
    { id: "name", title: "令牌", cell: (token) => <div><p className="font-medium">{token.name}</p><p className="mt-1 text-xs text-muted-foreground">创建于 {formatTime(token.createdAt)}</p></div> },
    { id: "scope", title: "权限说明", cell: () => <p className="text-xs text-muted-foreground">与当前账户角色实时一致（不含改密码与凭证管理）</p> },
    { id: "expires", title: "到期 / 最近使用", cell: (token) => <div className="whitespace-nowrap text-xs">{formatTime(token.expiresAt)}<p className="mt-1 text-muted-foreground">最近使用：{formatTime(token.lastUsedAt)}</p></div> },
    { id: "action", title: "状态与操作", cell: (token) => token.revokedAt ? <Badge variant="secondary">已撤销</Badge> : new Date(token.expiresAt).getTime() <= Date.now() ? <Badge variant="secondary">已过期</Badge> : <ConfirmAction label="撤销" destructive description={`撤销「${token.name}」后，使用该凭证的 API、CLI 或 MCP 将无法继续请求。不会自动取消已有任务。`} onConfirm={async () => { await platform.identity.revokeAccessToken({ tokenId: token.id }); await refresh(); }} /> },
  ]} /> : <Empty title="还没有个人访问令牌" description="创建个人访问令牌后，可直接用于 API、CLI 或远程 MCP（Bearer 认证）。" />}</QueryState></div>;
}
function TokenCreate({ onCreated }: { onCreated: (plaintext: string) => Promise<void> }) {
  return <section className="section max-w-2xl"><h3 className="section-title">创建个人访问令牌</h3><p className="mb-6 text-sm text-muted-foreground">令牌权限与你当前在页面上的业务与管理权限保持一致，随角色变更实时生效，最长有效 90 天。不包含改密码和个人凭证管理能力。</p><DataForm submitLabel="创建令牌" fields={[{ name: "name", label: "令牌名称", schema: required.max(100, "最多 100 字符") }, { name: "days", label: "有效期", value: "30", options: [{ value: "7", label: "7 天" }, { value: "30", label: "30 天" }, { value: "90", label: "90 天" }], schema: z.enum(["7", "30", "90"]) }]} onSubmit={async (value) => {
    const response = await platform.identity.createAccessToken({ name: value.name, expiresAt: new Date(Date.now() + Number(value.days) * 86400000).toISOString() });
    if (!response.plaintext) throw new Error("服务端没有返回令牌明文，请检查令牌列表后再决定是否重试。");
    await onCreated(response.plaintext);
  }} /></section>;
}
