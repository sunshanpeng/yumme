import { create } from "@bufbuild/protobuf";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { UserSchema } from "../gen/platform/v1/identity_pb";
import { platform } from "../lib/platform";
import { SessionContext } from "../lib/queries";
import { TooltipProvider } from "../components/ui/tooltip";
import { WorkspaceDatabasesPage } from "./databases";

// The real Radix Select hangs jsdom when opened inside a Radix Dialog: pnpm resolves two
// @radix-ui/react-focus-scope copies (1.3.1 via react-dialog, 1.3.2 via react-select) and the
// nested scopes recurse on focusin/focus forever (radix-ui/primitives#4189). Page-level selects
// stay on the real component (see delivery.test.tsx); dialog tests use this behavior-compatible
// stub until the dependency tree dedupes focus-scope.
vi.mock("../components/ui/select", async () => {
  const React = await import("react");
  const SelectTrigger = (_props: Record<string, unknown> & { children?: React.ReactNode }) => null;
  const SelectValue = (_props: Record<string, unknown> & { placeholder?: string }) => null;
  const SelectContent = (_props: Record<string, unknown> & { children?: React.ReactNode }) => null;
  const SelectItem = (_props: Record<string, unknown> & { value: string; children?: React.ReactNode }) => null;
  type SelectElement = React.ReactElement<Record<string, unknown> & { children?: React.ReactNode }>;
  function Select({
    value,
    onValueChange,
    children,
  }: {
    value: string;
    onValueChange: (next: string) => void;
    children?: React.ReactNode;
  }) {
    const [open, setOpen] = React.useState(false);
    const items: Array<{ value: string; children: React.ReactNode }> = [];
    let placeholder = "";
    let triggerRest: Record<string, unknown> = {};
    for (const child of React.Children.toArray(children)) {
      const element = child as SelectElement;
      if (element.type === SelectTrigger) {
        const { children: triggerChildren, ...rest } = element.props;
        triggerRest = rest;
        React.Children.forEach(triggerChildren, (inner) => {
          const valueElement = inner as SelectElement & { props: { placeholder?: string } };
          if (valueElement.type === SelectValue) placeholder = valueElement.props.placeholder ?? "";
        });
      } else if (element.type === SelectContent) {
        for (const item of React.Children.toArray(element.props.children)) {
          const itemElement = item as SelectElement;
          items.push({ value: String(itemElement.props.value), children: itemElement.props.children as React.ReactNode });
        }
      }
    }
    const selected = items.find((item) => item.value === value);
    return (
      <span>
        <button type="button" role="combobox" {...triggerRest} onClick={() => setOpen((current) => !current)}>
          {selected ? selected.children : placeholder}
        </button>
        {open &&
          items.map((item) => (
            <button
              key={item.value}
              type="button"
              role="option"
              aria-selected={item.value === value}
              onClick={() => {
                onValueChange(item.value);
                setOpen(false);
              }}
            >
              {item.children}
            </button>
          ))}
      </span>
    );
  }
  return { Select, SelectTrigger, SelectValue, SelectContent, SelectItem };
});

type Message = Record<string, unknown>;

function dbFixture(overrides: Message = {}): Message {
  return {
    id: "db1",
    workspaceId: "w1",
    name: "order-db",
    engine: "POSTGRES",
    version: "18",
    desiredState: "RUNNING",
    observedState: "RUNNING",
    storageSizeGib: 2,
    cpuMillis: 250,
    memoryMib: 256,
    username: "app",
    databaseName: "app",
    serviceHost: "order-db.prod-team.svc.cluster.local",
    servicePort: 5432,
    generation: 1n,
    lastError: "",
    lastObservedAt: "2026-12-12T16:00:00Z",
    createdAt: "2026-12-12T15:00:00Z",
    updatedAt: "2026-12-12T15:00:00Z",
    ...overrides,
  };
}

const CONNECTION_URL = "postgres://app:s3cret-password@order-db.prod-team.svc.cluster.local:5432/app";

function mountPage({ canManage = true, rows }: { canManage?: boolean; rows: Message[] }) {
  const store = [...rows];
  const calls: Record<string, Message[]> = {};
  vi.spyOn(platform.transport, "unary").mockImplementation(async (method, _signal, _timeout, _header, message) => {
    (calls[method.name] ??= []).push(message as Message);
    const request = message as unknown as Message;
    let values: Message = {};
    if (method.name === "ListDatabases") {
      values = { databases: store };
    } else if (method.name === "CreateDatabase") {
      store.push(
        dbFixture({
          id: `db-${store.length + 1}`,
          name: String(request.name),
          engine: String(request.engine),
          version: String(request.version),
          storageSizeGib: Number(request.storageSizeGib),
          cpuMillis: Number(request.cpuMillis),
          memoryMib: Number(request.memoryMib),
          databaseName: String(request.databaseName),
          observedState: "PENDING",
          desiredState: "RUNNING",
          serviceHost: "",
          servicePort: 0,
        }),
      );
      values = { database: store.at(-1) };
    } else if (method.name === "RevealDatabaseCredentials") {
      values = {
        username: "app",
        password: "s3cret-password",
        databaseName: "app",
        host: "order-db.prod-team.svc.cluster.local",
        port: 5432,
        connectionUrl: CONNECTION_URL,
      };
    } else if (method.name === "ChangeDatabaseState") {
      const row = store.find((item) => item.id === request.databaseId);
      if (row) row.observedState = request.action === "STOP" ? "STOPPED" : "RUNNING";
      values = { database: row };
    } else if (method.name === "DeleteDatabase") {
      const index = store.findIndex((item) => item.id === request.databaseId);
      if (index >= 0) store.splice(index, 1);
      values = {};
    }
    return {
      stream: false,
      service: method.parent,
      method,
      header: new Headers(),
      trailer: new Headers(),
      message: create(method.output, values as never),
    };
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  const user = create(UserSchema, { id: "u1", username: "admin", status: "ACTIVE", authVersion: 1n });
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <SessionContext.Provider value={user}>
          <WorkspaceDatabasesPage workspaceId="w1" canManage={canManage} />
        </SessionContext.Provider>
      </TooltipProvider>
    </QueryClientProvider>,
  );
  return { calls, store, client };
}

function stubClipboard() {
  const writeText = vi.fn<(text: string) => Promise<void>>().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  return writeText;
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("工作空间 · 托管数据库", () => {
  it("列出数据库并展示引擎版本、状态徽章、规格与内网地址", async () => {
    mountPage({
      rows: [
        dbFixture(),
        dbFixture({
          id: "db2",
          name: "cache-db",
          engine: "REDIS",
          version: "8",
          observedState: "STOPPED",
          desiredState: "STOPPED",
          cpuMillis: 100,
          memoryMib: 128,
          storageSizeGib: 1,
          serviceHost: "",
          servicePort: 0,
        }),
      ],
    });
    expect(await screen.findByText("order-db")).toBeTruthy();
    expect(screen.getByText("cache-db")).toBeTruthy();
    expect(screen.getByText("PostgreSQL")).toBeTruthy();
    expect(screen.getByText("Redis")).toBeTruthy();
    expect(screen.getByText("运行中")).toBeTruthy();
    expect(screen.getByText("已停止")).toBeTruthy();
    expect(screen.getByText("CPU 250m · 内存 256 MiB · 存储 2 GiB")).toBeTruthy();
    expect(screen.getByText("order-db.prod-team.svc.cluster.local:5432")).toBeTruthy();
    // Redis without a service host renders an em-dash placeholder instead of an address.
    expect(screen.getByRole("button", { name: "复制数据库 order-db 内网地址" })).toBeTruthy();
  });

  it("创建 PostgreSQL 数据库并刷新列表", async () => {
    const { calls } = mountPage({ rows: [dbFixture()] });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "创建数据库" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText("名称"), "analytics-db");
    await user.click(within(dialog).getByRole("button", { name: "创建数据库" }));

    await waitFor(() =>
      expect(calls.CreateDatabase?.[0]).toMatchObject({
        workspaceId: "w1",
        name: "analytics-db",
        engine: "POSTGRES",
        version: "18",
        storageSizeGib: 2,
        cpuMillis: 250,
        memoryMib: 256,
        databaseName: "app",
      }),
    );
    // The list query is invalidated and the new database row appears.
    expect(await screen.findByText("analytics-db")).toBeTruthy();
    expect(screen.getByText("准备中")).toBeTruthy();
  });

  it("创建弹窗根据引擎调整默认内存并隐藏 Redis 数据库名", async () => {
    mountPage({ rows: [dbFixture()] });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "创建数据库" }));
    const dialog = await screen.findByRole("dialog");
    expect((within(dialog).getByLabelText("内存（MiB）") as HTMLInputElement).value).toBe("256");

    await user.click(within(dialog).getByRole("combobox", { name: "数据库引擎" }));
    await user.click(await screen.findByRole("option", { name: /MySQL/ }));
    expect((within(dialog).getByLabelText("内存（MiB）") as HTMLInputElement).value).toBe("512");
    expect(within(dialog).getByLabelText("数据库名")).toBeTruthy();

    await user.click(within(dialog).getByRole("combobox", { name: "数据库引擎" }));
    await user.click(await screen.findByRole("option", { name: /Redis/ }));
    expect(within(dialog).queryByLabelText("数据库名")).toBeNull();
    expect(within(dialog).getByRole("button", { name: "取消" })).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "取消" }));
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("按需查看连接凭据：展示连接地址、掩码密码并复制", async () => {
    // userEvent.setup() attaches its own clipboard stub, so it must run before ours.
    const user = userEvent.setup();
    const writeText = stubClipboard();
    const { calls } = mountPage({ rows: [dbFixture()] });
    await user.click(await screen.findByRole("button", { name: "连接信息" }));
    const dialog = await screen.findByRole("dialog");

    expect(await within(dialog).findByText(CONNECTION_URL)).toBeTruthy();
    expect(within(dialog).getByText("查看连接凭据已记入审计日志。")).toBeTruthy();
    expect(calls.RevealDatabaseCredentials?.[0]).toMatchObject({ workspaceId: "w1", databaseId: "db1" });

    // Password stays masked until explicitly revealed.
    expect(within(dialog).getByText("••••••••••••")).toBeTruthy();
    expect(within(dialog).queryByText("s3cret-password")).toBeNull();
    await user.click(within(dialog).getByRole("button", { name: "显示密码" }));
    expect(await within(dialog).findByText("s3cret-password")).toBeTruthy();

    await user.click(within(dialog).getByRole("button", { name: "复制连接地址" }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith(CONNECTION_URL));
  });

  it("停止运行中的数据库发送 STOP 指令", async () => {
    const { calls } = mountPage({ rows: [dbFixture()] });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "停止" }));
    await waitFor(() =>
      expect(calls.ChangeDatabaseState?.[0]).toMatchObject({ workspaceId: "w1", databaseId: "db1", action: "STOP" }),
    );
  });

  it("删除数据库必须输入名称确认，并支持同时删除持久卷", async () => {
    const { calls } = mountPage({ rows: [dbFixture()] });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "删除" }));
    const dialog = await screen.findByRole("dialog");
    const confirmButton = within(dialog).getByRole("button", { name: "确认删除" }) as HTMLButtonElement;

    // Wrong or empty confirmation keeps the destructive button disabled.
    expect(confirmButton.disabled).toBe(true);
    await user.type(within(dialog).getByLabelText("确认删除数据库"), "order");
    expect(confirmButton.disabled).toBe(true);
    await user.type(within(dialog).getByLabelText("确认删除数据库"), "-db");
    expect(confirmButton.disabled).toBe(false);

    // Opt in to deleting the persistent volume data (PVC) before confirming.
    await user.click(within(dialog).getByRole("switch", { name: "同时删除持久卷数据（PVC）" }));
    await user.click(confirmButton);
    await waitFor(() =>
      expect(calls.DeleteDatabase?.[0]).toMatchObject({
        workspaceId: "w1",
        databaseId: "db1",
        deleteVolume: true,
        confirmName: "order-db",
      }),
    );
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("只读视图不提供管理入口", async () => {
    mountPage({ canManage: false, rows: [dbFixture()] });
    expect(await screen.findByText("order-db")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "创建数据库" })).toBeNull();
    expect(screen.queryByRole("button", { name: "连接信息" })).toBeNull();
    expect(screen.queryByRole("button", { name: "停止" })).toBeNull();
    expect(screen.queryByRole("button", { name: "删除" })).toBeNull();
  });
});
