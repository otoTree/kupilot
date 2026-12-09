import { expect, test } from "@playwright/test";

test("tenant administrator can prepare a project without manual validation", async ({
  page,
}) => {
  await page.goto("/");
  if (process.env.E2E_AUTH_MODE === "oidc") {
    await page.getByRole("button", { name: "登录" }).click();
    await page
      .getByRole("textbox", { name: "email address" })
      .fill("dev@kupilot.local");
    await page
      .getByRole("textbox", { name: "Password" })
      .fill("kupilot-dev-only");
    await page.getByRole("button", { name: "Login" }).click();
  }
  await expect(page.getByRole("heading", { name: "交付概览" })).toBeVisible();
  await expect(page.getByLabel("当前企业")).toHaveValue(
    "10000000-0000-0000-0000-000000000001",
  );
  await expect(page.getByRole("heading", { name: "成员与角色" })).toBeVisible();
  await expect(page.getByText("可售部署目标")).toBeVisible();
  await expect(page.getByText("环境套餐配额")).toBeVisible();
  await expect(page.getByText("最新发布观察")).toBeVisible();
  await expect(page.getByRole("button", { name: "刷新状态" })).toBeVisible();
  await expect(page.getByRole("button", { name: "获取最近日志" })).toBeVisible();

  await page.getByRole("button", { name: "＋ 新建项目" }).click();
  await expect(page.getByRole("heading", { name: "新建项目" })).toBeVisible();
  await page.getByLabel("项目名称").fill("自动化验收项目");
  await page.getByLabel("项目标识").fill("automated-acceptance");
  await expect(page.getByRole("button", { name: "创建项目" })).toBeEnabled();
});
