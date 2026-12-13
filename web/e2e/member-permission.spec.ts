// 建户与权限门控真实流：全局管理员在「用户与安全」创建真实用户（无初始密码，
// 一次性激活链接 /reset-password#token= 仅展示一次）→ 新浏览器上下文消费链接
// 设置密码激活 → 全局管理员在工作空间管理「成员与授权」按用户名直接添加成员 →
// 按服务端授权语义断言真实可见性（access.go：普通成员必须被加入应用才可见应用，
// 列表在查询阶段过滤，不是前端隐藏）→ 管理员在应用「成员与权限」授予应用角色 →
// 可见性真实变化。凭证只读环境变量；激活链接只在内存流转，不写文件。
import { expect, type Page, test } from "@playwright/test";
import { expectCleanResponsiveLayout } from "./layout-checks";

const adminUsername = process.env.YUMME_E2E_USERNAME;
const adminPassword = process.env.YUMME_E2E_PASSWORD;
const baseURL = process.env.YUMME_E2E_BASE_URL ?? "http://127.0.0.1:8080";
const origin = new URL(baseURL).origin;
const run = Date.now().toString(36);
const workspaceName = `e2e 权限空间 ${run}`;
const slug = `e2e-perm-${run}`;
const appName = `e2e-perm-app-${run}`;
// 创建用户并激活的新成员账号与密码（服务端要求密码 12～128 字节）。
const memberUsername = `e2e-member-${run}`;
const memberPassword = `e2e-member-pass-${run}`;

async function login(page: Page, username?: string, password?: string) {
  await page.goto("/login");
  await page.getByLabel("用户名").fill(username ?? adminUsername!);
  await page.getByLabel("密码", { exact: true }).fill(password ?? adminPassword!);
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await expect(page.getByRole("heading", { name: "你的工作空间" })).toBeVisible();
}

// 列表随运行累积且分页每页 24 条；目标行可能落在后续页，逐页查找。
async function findRow(page: Page, pattern: RegExp, label: string) {
  // Wait for the table data rows to finish loading after reload or navigation over WAN.
  await page.locator("table tbody tr").first().waitFor({ state: "visible", timeout: 10000 });
  for (let index = 0; index < 12; index++) {
    const row = page.getByRole("row", { name: pattern });
    if (await row.count()) {
      await row.first().waitFor({ state: "visible" });
      return row.first();
    }
    const next = page.getByRole("button", { name: /下一页/ });
    if (!(await next.count()) || !(await next.isEnabled())) break;
    await next.click();
    await page.waitForTimeout(150);
  }
  await page.waitForTimeout(500);
  for (let index = 0; index < 12; index++) {
    const row = page.getByRole("row", { name: pattern });
    if (await row.count()) {
      await row.first().waitFor({ state: "visible" });
      return row.first();
    }
    const next = page.getByRole("button", { name: /下一页/ });
    if (!(await next.count()) || !(await next.isEnabled())) break;
    await next.click();
    await page.waitForTimeout(150);
  }
  throw new Error(`${label} 在全部分页中未找到`);
}

test("建户激活、直接添加成员、登录与权限门控真实流", async ({ page, browser }) => {
  test.skip(!adminUsername || !adminPassword, "由父级提供真实实例的 E2E 用户环境变量");
  // 流程覆盖两个登录会话与多次跨页等待，默认 30 秒不够。
  test.setTimeout(120_000);
  await login(page);

  // 自建专用空间与应用，避免依赖其他 spec 的运行数据。
  await page.getByRole("button", { name: "账户菜单" }).click();
  await page.getByRole("menuitem", { name: "全局管理" }).click();
  await expect(page.getByRole("heading", { name: "全部工作空间" })).toBeVisible();
  await page.getByRole("button", { name: "创建空间" }).first().click();
  const wsDialog = page.getByRole("dialog");
  await wsDialog.getByLabel("工作空间名称").fill(workspaceName);
  await wsDialog.getByLabel("空间标识").fill(slug);
  await wsDialog.getByLabel("空间说明").fill("E2E 建户与权限用工作空间。");
  await wsDialog.getByRole("button", { name: "创建工作空间" }).click();
  // 弹窗关闭 = 创建 RPC 已真实成功返回；此后刷新才不会打断在途请求。
  await expect(wsDialog).toHaveCount(0, { timeout: 10000 });
  // 刷新后列表与游标同代，跨页查找新空间才可靠（创建触发的局部刷新与
  // findRow 的翻页存在时序竞态，数据量跨过单页 24 条后不稳定，已如实记录）。
  await page.reload();
  await expect(page.getByRole("table", { name: "全部工作空间" }).or(page.getByText("尚无工作空间"))).toBeVisible({ timeout: 10000 });
  await expect(await findRow(page, new RegExp(slug), "新建工作空间")).toBeVisible({ timeout: 10000 });

  await page.goto("/");
  await page.getByRole("link").filter({ hasText: slug }).click();
  await page.getByRole("button", { name: "创建应用" }).first().click();
  const appDialog = page.getByRole("dialog");
  await appDialog.getByLabel("应用名称").fill(appName);
  await appDialog.getByRole("button", { name: "创建并配置" }).click();
  await page.waitForURL(/\/deployments\/runtime-config$/, { timeout: 15000 });
  const appPath = page.url().replace(/\/deployments\/runtime-config$/, "");

  // 全局管理员在「用户与安全」创建真实用户：无初始密码，激活链接仅展示一次。
  await page.goto("/platform/users");
  await expect(page.getByRole("table", { name: "实例用户" })).toBeVisible({ timeout: 10000 });
  await page.getByRole("button", { name: "创建用户", exact: true }).click();
  const createDialog = page.getByRole("dialog");
  await createDialog.getByLabel("用户名").fill(memberUsername);
  await createDialog.getByRole("button", { name: "创建用户" }).click();

  // 激活链接只展示一次：明文含一次性令牌，关闭后不可再现。
  const secret = page.locator("section[aria-label='激活链接已生成（仅展示一次）']");
  await expect(secret).toBeVisible({ timeout: 10000 });
  const activationLink = (await secret.locator("code").textContent())!.trim();
  expect(activationLink.startsWith(`${origin}/reset-password#token=`), "激活链接应包含一次性令牌").toBe(true);
  await expect(createDialog.getByText(/链接有效期至/)).toBeVisible();
  await createDialog.getByRole("button", { name: "完成并关闭" }).click();
  await expect(page.getByText("ym_act_").and(page.locator("code"))).toHaveCount(0);
  await expect(await findRow(page, new RegExp(memberUsername), "新创建用户")).toBeVisible({ timeout: 10000 });

  // 新浏览器上下文消费激活链接：真实设置密码完成首次激活。
  const memberContext = await browser.newContext();
  const memberPage = await memberContext.newPage();
  await memberPage.goto(activationLink);
  await expect(memberPage.getByRole("heading", { name: "设置 / 重置密码" })).toBeVisible();
  await expect(memberPage.getByLabel("激活 / 重置令牌")).toHaveValue(/^ym_act_/);
  // 前端校验密码长度：短密码被表单拦截，不会到达服务端。
  await memberPage.getByLabel("新密码", { exact: true }).fill("e2e-short");
  await memberPage.getByLabel("确认新密码", { exact: true }).fill("e2e-short");
  await memberPage.getByRole("button", { name: "设置新密码" }).click();
  await expect(memberPage.getByText("密码必须为 12～128 个字节")).toBeVisible({ timeout: 10000 });
  await memberPage.getByLabel("新密码", { exact: true }).fill(memberPassword);
  await memberPage.getByLabel("确认新密码", { exact: true }).fill(memberPassword);
  await memberPage.getByRole("button", { name: "设置新密码" }).click();
  await expect(memberPage.getByText("密码已保存。请使用新密码登录。")).toBeVisible({ timeout: 10000 });

  // 激活一次性：同一链接再次提交被服务端拒绝（令牌已消费，查询直接未命中）。
  await memberPage.goto("/login");
  await memberPage.goto(activationLink);
  await memberPage.getByLabel("新密码", { exact: true }).fill(memberPassword);
  await memberPage.getByLabel("确认新密码", { exact: true }).fill(memberPassword);
  await memberPage.getByRole("button", { name: "设置新密码" }).click();
  await expect(memberPage.getByText("资源不存在、已归档，或当前账户无权访问。")).toBeVisible();

  // 新成员登录（新账号，独立频控配额）。
  await login(memberPage, memberUsername, memberPassword);

  // 管理员在工作空间管理「成员与授权」按用户名直接添加成员。
  // The previous step leaves the page on /platform/users, whose top bar has no
  // workspace switcher; go back to the workspace route first.
  await page.goto(`/w/${slug}/apps`);
  await expect(page.getByRole("button", { name: "切换工作空间" })).toBeVisible({ timeout: 10000 });
  await page.getByRole("button", { name: "切换工作空间" }).click();
  await page.getByRole("menuitem", { name: "空间管理" }).click();
  await expect(page.getByRole("heading", { name: "工作空间管理" })).toBeVisible();
  await page.getByRole("link", { name: "成员与授权", exact: true }).click();
  await expect(page.getByRole("heading", { name: "成员与授权概览" })).toBeVisible();
  await expectCleanResponsiveLayout(page);
  await page.getByRole("button", { name: "添加成员" }).first().click();
  const addDialog = page.getByRole("dialog");
  await addDialog.getByLabel("用户名").fill(memberUsername);
  await addDialog.getByLabel("空间角色").click();
  await page.getByRole("option", { name: "普通成员", exact: true }).click();
  await addDialog.getByRole("button", { name: "添加成员" }).click();
  await expect(await findRow(page, new RegExp(memberUsername), "新成员行")).toBeVisible({ timeout: 10000 });

  // 权限门控：成员可见被加入的空间，但看不到任何未授权应用（查询阶段过滤的空态）。
  // The member logged in before the admin granted access; reload so the
  // workspace list refetches and the newly granted workspace appears.
  await memberPage.reload();
  await memberPage.getByRole("link").filter({ hasText: slug }).click();
  await expect(memberPage.getByRole("heading", { name: "从你的第一个应用开始" })).toBeVisible();
  await expect(memberPage.getByText("当前没有已授权的应用，请联系空间管理员授予应用访问权限。")).toBeVisible();
  await expect(memberPage.getByRole("button", { name: "创建应用" })).toHaveCount(0);
  await expect(memberPage.getByRole("link", { name: "空间管理" })).toHaveCount(0);
  // 直接访问应用详情 URL 同样被拒（服务端 NotFound，不是前端隐藏）。
  await memberPage.goto(appPath);
  await expect(memberPage.getByText("资源不存在、已归档，或当前账户无权访问。")).toBeVisible();
  await expect(memberPage.getByRole("heading", { name: appName })).toHaveCount(0);
  // 普通成员的账户菜单没有全局管理入口（仅实例管理员可见）。
  await memberPage.goto("/");
  await memberPage.getByRole("button", { name: "账户菜单" }).click();
  await expect(memberPage.getByRole("menuitem", { name: "全局管理" })).toHaveCount(0);
  await memberPage.keyboard.press("Escape");

  // 管理员在应用「成员与权限」把新成员授为开发者（应用配置中的真实授权入口）。
  await page.goto(`${appPath}/settings/access`);
  await expect(page.getByRole("heading", { name: "成员与权限" })).toBeVisible();
  await expectCleanResponsiveLayout(page);
  await page.getByRole("button", { name: "授予成员权限" }).first().click();
  const grantDialog = page.getByRole("dialog");
  await grantDialog.getByLabel("空间成员").click();
  await page.getByRole("option", { name: memberUsername, exact: true }).click();
  await grantDialog.getByLabel("应用角色").click();
  await page.getByRole("option", { name: /^开发者/ }).click();
  await grantDialog.getByRole("button", { name: "保存应用授权" }).click();
  await expect(grantDialog).toHaveCount(0, { timeout: 10000 });
  const grantRow = await findRow(page, new RegExp(memberUsername), "应用成员授权行");
  await expect(grantRow.getByText("开发者")).toBeVisible();

  // 行内「编辑角色」闭环：先调整为应用管理员并刷新复核持久化，再调回开发者验证权限收敛。
  await grantRow.getByRole("button", { name: "编辑角色", exact: true }).click();
  let roleDialog = page.getByRole("dialog");
  await roleDialog.getByLabel("应用角色").click();
  await page.getByRole("option", { name: /^应用管理员/ }).click();
  await roleDialog.getByRole("button", { name: "保存角色更改" }).click();
  await expect(roleDialog).toHaveCount(0, { timeout: 10000 });
  await page.reload();
  const promotedGrantRow = await findRow(page, new RegExp(memberUsername), "升级后的应用成员授权行");
  await expect(promotedGrantRow.getByText("应用管理员")).toBeVisible({ timeout: 10000 });
  await promotedGrantRow.getByRole("button", { name: "编辑角色", exact: true }).click();
  roleDialog = page.getByRole("dialog");
  await roleDialog.getByLabel("应用角色").click();
  await page.getByRole("option", { name: /^开发者/ }).click();
  await roleDialog.getByRole("button", { name: "保存角色更改" }).click();
  await expect(roleDialog).toHaveCount(0, { timeout: 10000 });
  await expect((await findRow(page, new RegExp(memberUsername), "恢复开发者后的授权行")).getByText("开发者")).toBeVisible();

  // 新成员复核：应用可见性真实变化（可进入应用详情，具备开发者能力入口，
  // 但仍没有成员与权限管理入口——developer 角色不含 member:write）。
  await memberPage.goto("/");
  await memberPage.getByRole("link").filter({ hasText: slug }).click();
  const appCard = memberPage.getByRole("link").filter({ hasText: appName });
  await expect(appCard).toBeVisible({ timeout: 10000 });
  await appCard.click();
  await expect(memberPage.getByRole("heading", { name: appName })).toBeVisible({ timeout: 10000 });
  await expect(memberPage.getByRole("link", { name: "构建", exact: true })).toBeVisible();
  await expect(memberPage.getByRole("link", { name: "部署与运行", exact: true })).toBeVisible();
  await expect(memberPage.getByRole("link", { name: "成员与权限" })).toHaveCount(0);

  // 全局管理员在「用户与安全」编辑成员并授予全局管理员身份：无需重新登录即可实时生效，随后收回并复核。
  await page.goto("/platform/users");
  await expect(page.getByRole("table", { name: "实例用户" })).toBeVisible();
  const userRow = await findRow(page, new RegExp(memberUsername), "新成员用户行");
  await userRow.getByRole("button", { name: "编辑", exact: true }).click();
  let editDialog = page.getByRole("dialog");
  await editDialog.getByRole("switch", { name: "全局管理员" }).click();
  await editDialog.getByRole("button", { name: "保存更改" }).click();
  await expect(editDialog).toHaveCount(0, { timeout: 10000 });
  await expect((await findRow(page, new RegExp(memberUsername), "提权后用户行")).getByText("全局管理员")).toBeVisible();
  await page.reload();
  await expect((await findRow(page, new RegExp(memberUsername), "提权持久化行")).getByText("全局管理员")).toBeVisible({ timeout: 10000 });

  await memberPage.goto("/platform/users");
  await expect(memberPage.getByRole("table", { name: "实例用户" })).toBeVisible({ timeout: 10000 });

  const promotedRow = await findRow(page, new RegExp(memberUsername), "收回全局管理员行");
  await promotedRow.getByRole("button", { name: "编辑", exact: true }).click();
  editDialog = page.getByRole("dialog");
  await editDialog.getByRole("switch", { name: "全局管理员" }).click();
  await editDialog.getByRole("button", { name: "保存更改" }).click();
  await expect(editDialog).toHaveCount(0, { timeout: 10000 });
  await page.reload();
  await expect((await findRow(page, new RegExp(memberUsername), "降级持久化行")).getByText("普通用户")).toBeVisible({ timeout: 10000 });

  await memberPage.goto("/platform/users");
  await expect(memberPage.getByText("此页面仅供全局管理员使用。")).toBeVisible({ timeout: 10000 });

  await memberContext.close();
});
