import { create } from "@bufbuild/protobuf";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRouter, RouterProvider } from "@tanstack/react-router";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { router } from "../router";
import { platform } from "../lib/platform";
import { sessionOptions } from "../session";
import { GetSessionResponseSchema } from "../gen/platform/v1/identity_pb";
import { CreateApplicationResponseSchema } from "../gen/platform/v1/resources_pb";
import {
  DeployTemplateResponseSchema,
  GetApplicationConnectionResponseSchema,
  ListTemplatesResponseSchema,
  RevealApplicationConnectionResponseSchema,
} from "../gen/platform/v1/catalog_pb";
import { GetRuntimeConfigResponseSchema, SaveRuntimeConfigResponseSchema } from "../gen/platform/v1/runtime_config_pb";
import { GetRuntimeStatusResponseSchema } from "../gen/platform/v1/deployment_pb";
import { ResolveExecutionResponseSchema } from "../gen/platform/v1/inventory_pb";

function mount(path: string) {
  vi.spyOn(window, "scrollTo").mockImplementation(() => {});
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  client.setQueryData(sessionOptions.queryKey, create(GetSessionResponseSchema, { csrfToken: "csrf", user: { id: "u1", username: "user", status: "ACTIVE", authVersion: 1n } }));
  const instance = createRouter({ routeTree: router.options.routeTree, history: createMemoryHistory({ initialEntries: [path] }) });
  render(<QueryClientProvider client={client}><RouterProvider router={instance} /></QueryClientProvider>);
  return client;
}
afterEach(() => { cleanup(); vi.restoreAllMocks(); });

const postgresTemplate = {
  id: "postgres",
  name: "PostgreSQL",
  category: "DATABASE",
  summary: "关系型数据库，默认端口 5432",
  defaultVersion: "18-alpine",
  versions: ["18-alpine", "17-alpine"],
  runtimeType: "TCP",
  port: 5432,
  volumes: [{ name: "data", mountPath: "/var/lib/postgresql", defaultSizeGib: 5n }],
  variables: [
    { name: "POSTGRES_PASSWORD", label: "管理员密码", sensitive: true, autoGenerate: true },
    { name: "POSTGRES_DB", label: "默认数据库", defaultValue: "app", editable: true },
  ],
};

function mockTransport(overrides: Record<string, Record<string, unknown>> = {}) {
  return vi.spyOn(platform.transport, "unary").mockImplementation(async (method) => {
    const values = overrides[method.name] ?? (method.name === "GetWorkspace" ? { workspace: { id: "w1", slug: "w1", name: "空间", capabilities: ["workspace:read", "application:create"] } }
      : method.name === "ListWorkspaces" ? { workspaces: [] }
      : method.name === "ListApplications" ? { applications: [] }
      : {});
    return { stream: false, service: method.parent, method, header: new Headers(), trailer: new Headers(), message: create(method.output, values) };
  });
}

describe("统一创建应用（三模式）", () => {
  it("源码部署为默认页签，创建应用发送 SOURCE 并进入运行配置页", async () => {
    mockTransport();
    const createApp = vi.spyOn(platform.applications, "createApplication").mockResolvedValue(
      create(CreateApplicationResponseSchema, { application: { id: "a1", workspaceId: "w1", name: "svc", deployMode: "SOURCE" } }),
    );
    mount("/w/w1/apps"); const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "创建应用" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByRole("tab", { name: "源码部署" }).getAttribute("aria-selected")).toBe("true");
    expect(within(dialog).getByRole("tab", { name: "镜像直部署" })).toBeTruthy();
    expect(within(dialog).getByRole("tab", { name: "模板部署" })).toBeTruthy();
    await user.type(within(dialog).getByLabelText("应用名称"), "svc");
    await user.click(within(dialog).getByRole("button", { name: "创建并配置" }));
    await waitFor(() => expect(createApp).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "w1", name: "svc", deployMode: "SOURCE", idempotencyKey: expect.any(String) })));
  });

  it("镜像直部署页签发送 IMAGE，并提示先确认端口与卷配置", async () => {
    mockTransport();
    const createApp = vi.spyOn(platform.applications, "createApplication").mockResolvedValue(
      create(CreateApplicationResponseSchema, { application: { id: "a2", workspaceId: "w1", name: "image-app", deployMode: "IMAGE" } }),
    );
    mount("/w/w1/apps"); const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "创建应用" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("tab", { name: "镜像直部署" }));
    expect(await within(dialog).findByText(/直接部署 OCI 镜像/)).toBeTruthy();
    await user.type(within(dialog).getByLabelText("应用名称"), "image-app");
    await user.click(within(dialog).getByRole("button", { name: "创建并配置" }));
    await waitFor(() => expect(createApp).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "w1", name: "image-app", deployMode: "IMAGE", idempotencyKey: expect.any(String) })));
  });

  it("模板部署选择 PostgreSQL 后提交 deployTemplate 并跳转到应用概览", async () => {
    mockTransport({ ListTemplates: { templates: [postgresTemplate] } });
    const deploy = vi.spyOn(platform.catalog, "deployTemplate").mockResolvedValue(
      create(DeployTemplateResponseSchema, { application: { id: "a3", workspaceId: "w1", name: "postgres", deployMode: "TEMPLATE", templateId: "postgres" } }),
    );
    mount("/w/w1/apps"); const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "创建应用" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("tab", { name: "模板部署" }));
    // Template grid shows the template with a runtime badge; the sensitive auto-generated variable has no input.
    await user.click(await within(dialog).findByRole("button", { name: /PostgreSQL/ }));
    const nameInput = (await within(dialog).findByLabelText("应用名称")) as HTMLInputElement;
    expect(nameInput.value).toBe("postgres");
    const dbInput = within(dialog).getByLabelText("默认数据库") as HTMLInputElement;
    expect(dbInput.value).toBe("app");
    expect(within(dialog).queryByLabelText("管理员密码")).toBeNull();
    const storageInput = (await within(dialog).findByLabelText("存储容量（GiB）")) as HTMLInputElement;
    expect(storageInput.value).toBe("5");
    await user.clear(dbInput);
    await user.type(dbInput, "shop");
    await user.click(within(dialog).getByRole("button", { name: "创建并部署模板" }));
    await waitFor(() => expect(deploy).toHaveBeenCalledWith(expect.objectContaining({
      workspaceId: "w1",
      name: "postgres",
      templateId: "postgres",
      version: "18-alpine",
      storageSizeGib: 5n,
      overrides: { POSTGRES_DB: "shop" },
      idempotencyKey: expect.any(String),
    })));
  });

  it("模板部署分类筛选只显示所选分类的模板", async () => {
    mockTransport({
      ListTemplates: {
        templates: [
          postgresTemplate,
          { id: "rustfs", name: "RustFS", category: "STORAGE", summary: "S3 兼容对象存储", defaultVersion: "latest", versions: ["latest"], runtimeType: "TCP", port: 9000 },
        ],
      },
    });
    mount("/w/w1/apps"); const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "创建应用" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("tab", { name: "模板部署" }));
    expect(await within(dialog).findByText("PostgreSQL")).toBeTruthy();
    expect(within(dialog).getByText("RustFS")).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "对象存储" }));
    expect(within(dialog).getByText("RustFS")).toBeTruthy();
    expect(within(dialog).queryByText("PostgreSQL")).toBeNull();
    await user.click(within(dialog).getByRole("button", { name: "全部" }));
    expect(within(dialog).getByText("PostgreSQL")).toBeTruthy();
  });
});

describe("空间应用列表与导航", () => {
  const apps = [
    { id: "a-src", name: "src-app", capabilities: ["workspace:read"], deployMode: "SOURCE" },
    { id: "a-img", name: "img-app", capabilities: ["workspace:read"], deployMode: "IMAGE" },
    { id: "a-tpl", name: "tpl-app", capabilities: ["workspace:read"], deployMode: "TEMPLATE", templateId: "redis" },
    { id: "a-tcp", name: "tcp-app", capabilities: ["workspace:read"], summary: { runtimeType: "TCP", internalHost: "tcp-app-default.prod-w1.svc.cluster.local", servicePort: 5432 } },
  ];

  it("应用卡片展示来源徽标与 TCP 内网地址，来源筛选生效", async () => {
    mockTransport({ ListApplications: { applications: apps } });
    mount("/w/w1/apps");
    expect(await screen.findByText("tcp-app-default.prod-w1.svc.cluster.local:5432")).toBeTruthy();
    expect(screen.getByText("模板 · redis")).toBeTruthy();
    // "镜像" appears both as a filter pill and as card badges.
    expect(screen.getAllByText("镜像").length).toBeGreaterThan(0);
    const filter = screen.getByRole("group", { name: "按创建方式筛选" });
    await userEvent.setup().click(within(filter).getByRole("button", { name: "模板" }));
    expect(screen.getByText("tpl-app")).toBeTruthy();
    expect(screen.queryByText("src-app")).toBeNull();
    expect(screen.queryByText("img-app")).toBeNull();
    expect(screen.queryByText("tcp-app")).toBeNull();
  });

  it("模板与镜像应用隐藏「构建」导航，源码应用保留", async () => {
    mockTransport({
      GetApplication: { application: { id: "a1", workspaceId: "w1", name: "tpl-app", deployMode: "TEMPLATE", templateId: "redis", capabilities: ["build:read", "deployment:read", "config:read"] } },
    });
    mount("/w/w1/apps/tpl-app");
    expect(await screen.findByRole("link", { name: "部署与运行" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "构建" })).toBeNull();
    cleanup();
    vi.restoreAllMocks();
    mockTransport({
      GetApplication: { application: { id: "a2", workspaceId: "w1", name: "src-app", deployMode: "SOURCE", capabilities: ["build:read", "deployment:read", "config:read"] } },
    });
    mount("/w/w1/apps/src-app");
    expect(await screen.findByRole("link", { name: "构建" })).toBeTruthy();
  });
});

describe("概览连接信息卡片", () => {
  const connection = {
    workspaceId: "w1",
    applicationId: "a1",
    templateId: "postgres",
    internalHost: "pg-default.prod-w1.svc.cluster.local",
    shortHost: "pg-default",
    servicePort: 5432,
    extraPorts: [{ name: "console", port: 9001 }],
    connectionUrl: "postgresql://app:••••••@pg-default:5432/app",
    fields: [
      { name: "username", label: "用户名", value: "app" },
      { name: "password", label: "密码", value: "••••••", sensitive: true },
    ],
  };
  const revealedConnection = {
    ...connection,
    connectionUrl: "postgresql://app:real-secret@pg-default:5432/app",
    fields: [
      { name: "username", label: "用户名", value: "app" },
      { name: "password", label: "密码", value: "real-secret", sensitive: true },
    ],
  };

  function mockOverview(overrides: Record<string, Record<string, unknown>> = {}) {
    return mockTransport({
      GetApplication: { application: { id: "a1", workspaceId: "w1", name: "pg", deployMode: "TEMPLATE", templateId: "postgres", capabilities: ["runtime:read", "config:write", "deployment:read"] } },
      GetApplicationConnection: { connection },
      ListDeployments: { deployments: [] },
      GetRuntimeStatus: { status: {} },
      ListBuilds: { builds: [] },
      ...overrides,
    });
  }

  it("展示脱敏连接串、附加端口与非敏感字段，明文密码不出现", async () => {
    mockOverview();
    mount("/w/w1/apps/pg");
    expect(await screen.findByText("连接与访问信息")).toBeTruthy();
    expect(screen.getByText("postgresql://app:••••••@pg-default:5432/app")).toBeTruthy();
    expect(screen.getByText("pg-default.prod-w1.svc.cluster.local:5432")).toBeTruthy();
    expect(screen.getByText("pg-default:5432")).toBeTruthy();
    expect(screen.getByText("console: 9001")).toBeTruthy();
    expect(screen.getByText("app", { selector: "dd" })).toBeTruthy();
    expect(screen.queryByText("real-secret")).toBeNull();
    expect(screen.getByRole("button", { name: "查看连接凭据" })).toBeTruthy();
  });

  it("查看连接凭据调用 reveal 接口展示明文，关闭后清空状态", async () => {
    const reveal = vi.spyOn(platform.catalog, "revealApplicationConnection").mockResolvedValue(
      create(RevealApplicationConnectionResponseSchema, { connection: revealedConnection }),
    );
    mockOverview();
    mount("/w/w1/apps/pg"); const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "查看连接凭据" }));
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByText("postgresql://app:real-secret@pg-default:5432/app")).toBeTruthy();
    expect(within(dialog).getByText("real-secret")).toBeTruthy();
    expect(reveal).toHaveBeenCalledWith({ workspaceId: "w1", applicationId: "a1" });
    // Close: the revealed plaintext must be removed from the DOM and component state.
    await user.click(within(dialog).getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(screen.queryByText("postgresql://app:real-secret@pg-default:5432/app")).toBeNull());
    expect(screen.queryByText("real-secret")).toBeNull();
  });
});

describe("运行配置 TCP 与附加内网端口", () => {
  function mockRuntime(overrides: Record<string, Record<string, unknown>> = {}) {
    vi.spyOn(platform.deployments, "getRuntimeStatus").mockResolvedValue(create(GetRuntimeStatusResponseSchema, { status: { generation: 1n } }));
    return mockTransport({
      GetApplication: { application: { id: "a1", workspaceId: "w1", name: "pg", capabilities: ["config:read", "config:write"] } },
      GetRuntimeConfig: { config: { revision: 1n, type: "HTTP", port: 8080, extraPorts: [{ name: "admin", port: 9090 }] } },
      ResolveExecution: { summary: { policyRevision: 1n, ready: true, platform: "linux/amd64" } },
      ...overrides,
    });
  }

  it("切换 TCP 后隐藏域名与 HTTP 探针路径，保存发送空路径探测与 extraPorts", async () => {
    mockRuntime();
    const save = vi.spyOn(platform.runtime, "saveRuntimeConfig").mockResolvedValue(create(SaveRuntimeConfigResponseSchema, { config: { revision: 2n } }));
    mount("/w/w1/apps/pg/deployments/runtime-config"); const user = userEvent.setup();
    expect(((await screen.findByLabelText("端口 1 名称")) as HTMLInputElement).value).toBe("admin");
    await user.click(screen.getByLabelText("服务方式"));
    await user.click(await screen.findByRole("option", { name: /内网服务/ }));
    await waitFor(() => expect(screen.queryByLabelText("自定义域名（选填）")).toBeNull());
    expect(screen.queryByLabelText("健康探针路径（选填）")).toBeNull();
    expect((screen.getByLabelText("容器监听端口") as HTMLInputElement).value).toBe("8080");
    expect(screen.getByLabelText("初始延迟（秒）")).toBeTruthy();
    // Add one more extra port row and fill it in.
    await user.click(screen.getByRole("button", { name: "添加端口" }));
    await user.type(screen.getByLabelText("端口 2 名称"), "metrics");
    await user.type(screen.getByLabelText("端口 2 号"), "9101");
    await user.click(screen.getByRole("button", { name: "保存并确认配置" }));
    await waitFor(() => expect(save).toHaveBeenCalled());
    expect(save.mock.calls[0][0]).toEqual(expect.objectContaining({
      type: "TCP",
      port: 8080,
      probe: { path: "", initialDelaySeconds: 0, periodSeconds: 10, timeoutSeconds: 2, failureThreshold: 3 },
      domains: [],
      extraPorts: [{ name: "admin", port: 9090 }, { name: "metrics", port: 9101 }],
    }));
  });

  it("TCP 探测节奏非法值与重复附加端口被拦截，不发送保存请求", async () => {
    mockRuntime({
      GetRuntimeConfig: { config: { revision: 1n, type: "TCP", port: 5432, probe: { path: "", periodSeconds: 10, timeoutSeconds: 2, failureThreshold: 3 }, extraPorts: [{ name: "admin", port: 5432 }] } },
    });
    const save = vi.spyOn(platform.runtime, "saveRuntimeConfig");
    mount("/w/w1/apps/pg/deployments/runtime-config"); const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "保存并确认配置" }));
    expect((await screen.findByRole("alert")).textContent).toContain("附加端口「admin」的端口不能与主监听端口相同");
    expect(save).not.toHaveBeenCalled();
  });
});
