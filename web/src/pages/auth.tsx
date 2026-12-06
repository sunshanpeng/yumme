import { useId, useState } from "react";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, ArrowRight, ArrowUpRight, Eye, EyeOff, Hammer, LoaderCircle, Rocket, UploadCloud } from "lucide-react";
import { DataForm, Notice, passwordSchema, required } from "../components/console-kit";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { Label } from "../components/ui/label";
import { errorMessage, platform } from "../lib/platform";
import { useExternalLogin } from "../lib/queries";
import { sessionOptions } from "../session";

export function AuthPage({ mode }: { mode: "login" | "invite" | "reset" }) {
  const navigate = useNavigate();
  const client = useQueryClient();
  const search = useSearch({ strict: false }) as {
    token?: string;
    redirect?: string;
    return_request?: string;
    oidc_failed?: boolean;
  };
  const [completed, setCompleted] = useState(false);
  const externalLogin = useExternalLogin(mode === "login");
  const [openingExternal, setOpeningExternal] = useState(false);
  const [externalError, setExternalError] = useState("");
  const initialToken = new URLSearchParams(window.location.hash.slice(1)).get("token") ?? search.token ?? "";
  const title = mode === "login" ? "登录 Yumme" : mode === "invite" ? "加入工作空间" : "重置密码";

  return (
    <main
      id="main-content"
      className="mx-auto grid min-h-dvh w-full max-w-6xl items-center gap-12 px-5 py-10 md:grid-cols-[1.05fr_420px] md:gap-16 lg:px-12"
    >
      <section className="self-start md:self-center">
        <Link to="/" className="inline-block text-2xl font-bold tracking-tight">
          yumme<span className="text-muted-foreground">.</span>
        </Link>
        <div className="mt-10 hidden max-w-md md:block">
          <p className="mb-3 text-xs font-medium tracking-[0.14em] text-muted-foreground">你的应用，从这里开始</p>
          <h1 className="text-4xl font-semibold leading-[1.2] tracking-tight">
            专注应用。
            <br />
            让交付有条不紊。
          </h1>
          <p className="mt-5 max-w-sm text-sm leading-relaxed text-muted-foreground">
            统一管理工作空间、应用配置与访问权限。构建验证、发布上线与运行观测彼此独立，每一步直连真实控制面。
          </p>
          <div className="mt-8 flex items-center gap-3 rounded-lg border bg-card/80 px-4 py-3 text-xs text-muted-foreground">
            <span className="inline-flex items-center gap-1.5 font-medium text-foreground">
              <UploadCloud className="size-3.5 text-muted-foreground" aria-hidden="true" />
              源码
            </span>
            <ArrowRight className="size-3.5 shrink-0 text-border-strong" aria-hidden="true" />
            <span className="inline-flex items-center gap-1.5 font-medium text-foreground">
              <Hammer className="size-3.5 text-muted-foreground" aria-hidden="true" />
              构建
            </span>
            <ArrowRight className="size-3.5 shrink-0 text-border-strong" aria-hidden="true" />
            <span className="inline-flex items-center gap-1.5 font-medium text-foreground">
              <Rocket className="size-3.5 text-muted-foreground" aria-hidden="true" />
              部署与观测
            </span>
          </div>
          <div className="mt-10 border-t pt-4 text-xs tracking-wider text-muted-foreground">
            YUMME · APPLICATION CONSOLE
          </div>
        </div>
      </section>

      <section className="rounded-xl border bg-card p-6 shadow-xs sm:p-8">
        <h2 className="text-xl font-semibold tracking-tight">{title}</h2>
        <p className="mb-6 mt-1.5 text-sm text-muted-foreground">
          {mode === "login"
            ? "使用全局管理员或团队提供的本地账户。"
            : mode === "invite"
              ? "新账户请设置密码；已有账户请输入当前密码，以确认本人接受邀请。"
              : "使用管理员提供的一次性重置令牌，设置新密码。"}
        </p>

        {mode === "login" && search.oidc_failed && (
          <div className="mb-4">
            <Notice tone="error">外部登录失败。请重新登录，或联系全局管理员检查账户绑定。</Notice>
          </div>
        )}

        {completed ? (
          <div className="space-y-4">
            <Notice tone="success">
              {mode === "invite" ? "邀请已接受。请登录后进入工作空间。" : "密码已重置。请使用新密码登录。"}
            </Notice>
            <Button asChild className="w-full">
              <Link to="/login">
                前往登录
                <ArrowUpRight className="size-4" />
              </Link>
            </Button>
          </div>
        ) : mode === "login" ? (
          <LoginForm
            onSuccess={async () => {
              await client.cancelQueries();
              client.clear();
              const session = await client.fetchQuery(sessionOptions);
              if (!session.user) throw new Error("登录完成但未建立会话，请检查浏览器 Cookie 设置。");
              if (search.return_request && /^req_[A-Za-z0-9_-]{20,100}$/.test(search.return_request)) {
                await navigate({ to: "/authorize", search: { request_id: search.return_request } });
              } else {
                const target =
                  search.redirect?.startsWith("/") &&
                  !search.redirect.startsWith("//") &&
                  !search.redirect.startsWith("/login")
                    ? search.redirect
                    : "/";
                await navigate({ to: target });
              }
            }}
          />
        ) : (
          <DataForm
            key={mode}
            submitFullWidth
            submitLabel={mode === "invite" ? "接受邀请" : "重置密码"}
            fields={[
              {
                name: "token",
                label: mode === "invite" ? "邀请令牌" : "重置令牌",
                value: initialToken,
                schema: required,
                autoComplete: "off",
              },
              {
                name: "password",
                label: mode === "invite" ? "账户密码" : "新密码",
                type: "password",
                schema: passwordSchema,
                hint: "新密码必须为 12～128 个字节。",
                autoComplete: mode === "invite" ? "current-password" : "new-password",
              },
              ...(mode === "reset"
                ? [
                    {
                      name: "confirm",
                      label: "确认新密码",
                      type: "password",
                      schema: required,
                      autoComplete: "new-password",
                    },
                  ]
                : []),
            ]}
            onSubmit={async (value) => {
              if (mode === "invite") {
                await platform.identity.acceptInvitation({ token: value.token, password: value.password });
              } else {
                await platform.identity.completePasswordReset({ token: value.token, newPassword: value.password });
              }
              setCompleted(true);
              await navigate({ to: mode === "invite" ? "/accept-invite" : "/reset-password", replace: true });
            }}
          />
        )}

        {mode === "login" && externalLogin.data && (
          <div className="mt-5 space-y-3">
            <div className="relative flex items-center">
              <div className="h-px flex-1 bg-border" />
              <span className="px-3 text-xs text-muted-foreground">或</span>
              <div className="h-px flex-1 bg-border" />
            </div>
            <Button
              variant="outline"
              className="w-full"
              disabled={openingExternal}
              onClick={async () => {
                setOpeningExternal(true);
                setExternalError("");
                try {
                  await platform.startExternalLogin({
                    returnRequest: search.return_request,
                    redirect: search.redirect,
                  });
                } catch (error) {
                  setExternalError(error instanceof Error ? error.message : "外部登录暂不可用，请重试。");
                  setOpeningExternal(false);
                }
              }}
            >
              {openingExternal ? "正在打开登录…" : "使用团队身份登录"}
            </Button>
            {externalError && <Notice tone="error">{externalError}</Notice>}
          </div>
        )}

        {mode === "login" ? (
          <div className="mt-6 border-t pt-4 text-xs text-muted-foreground">
            没有账户或忘记密码？请联系实例或工作空间管理员。
          </div>
        ) : (
          <Link
            className="mt-6 inline-flex items-center gap-1.5 text-sm text-muted-foreground transition-colors hover:text-foreground"
            to="/login"
          >
            <ArrowLeft className="size-4" />
            返回登录
          </Link>
        )}
      </section>
    </main>
  );
}

function LoginForm({ onSuccess }: { onSuccess: () => Promise<void> }) {
  const id = useId();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (pending) return;
    if (!username.trim() || !password) {
      setError("请输入用户名和密码。");
      return;
    }
    setPending(true);
    setError("");
    try {
      await platform.identity.login({ username: username.trim(), password });
      await onSuccess();
    } catch (reason) {
      setError(errorMessage(reason));
    } finally {
      setPending(false);
    }
  }

  return (
    <form className="space-y-4" noValidate onSubmit={(event) => void submit(event)}>
      <div className="space-y-1.5">
        <Label htmlFor={`${id}-username`}>用户名</Label>
        <Input
          id={`${id}-username`}
          name="username"
          value={username}
          onChange={(event) => setUsername(event.target.value)}
          autoComplete="username"
          disabled={pending}
        />
      </div>
      <div className="space-y-1.5">
        <Label htmlFor={`${id}-password`}>密码</Label>
        <div className="relative">
          <Input
            id={`${id}-password`}
            name="password"
            type={showPassword ? "text" : "password"}
            value={password}
            onChange={(event) => setPassword(event.target.value)}
            autoComplete="current-password"
            disabled={pending}
            className="pr-9"
          />
          <button
            type="button"
            aria-label={showPassword ? "隐藏密码" : "显示密码"}
            onClick={() => setShowPassword((prev) => !prev)}
            className="absolute right-2 top-1/2 -translate-y-1/2 rounded p-1 text-muted-foreground transition-colors hover:text-foreground"
          >
            {showPassword ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
          </button>
        </div>
      </div>
      {error && <Notice tone="error">{error}</Notice>}
      <Button type="submit" disabled={pending} className="w-full">
        {pending ? (
          <>
            <LoaderCircle className="animate-spin" />
            正在登录…
          </>
        ) : (
          "登录"
        )}
      </Button>
    </form>
  );
}
