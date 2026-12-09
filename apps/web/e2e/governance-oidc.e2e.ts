import { expect, test, type Browser, type BrowserContext, type Page } from "@playwright/test";

const api = "http://127.0.0.1:18088/api/v1";
const password = "kupilot-dev-only";

async function loginAs(
  browser: Browser,
  email: string,
): Promise<{ context: BrowserContext; page: Page; token: string }> {
  const context = await browser.newContext();
  const page = await context.newPage();
  await page.goto("/");
  await page.getByRole("button", { name: "登录" }).click();
  await page.getByRole("textbox", { name: "email address" }).fill(email);
  await page.getByRole("textbox", { name: "Password" }).fill(password);
  await page.getByRole("button", { name: "Login" }).click();
  await expect(page.getByRole("heading", { name: "交付概览" })).toBeVisible();
  const token = await page.evaluate(() => {
    const key = Object.keys(window.sessionStorage).find((item) =>
      item.startsWith("oidc.user:"),
    );
    if (!key) return "";
    return JSON.parse(window.sessionStorage.getItem(key) || "{}").access_token || "";
  });
  expect(token).not.toBe("");
  const claims = JSON.parse(
    Buffer.from(token.split(".")[1], "base64url").toString("utf8"),
  );
  console.log(`OIDC identity ${email} subject=${claims.sub}`);
  const me = await context.request.get(`${api}/me`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  expect(me.status(), await me.text()).toBe(200);
  return { context, page, token };
}

async function clickAndWait(page: Page, label: string, path: RegExp) {
  const response = page.waitForResponse(
    (candidate) => path.test(candidate.url()) && candidate.request().method() === "POST",
  );
  await page.getByRole("button", { name: label }).click();
  return response;
}

test("OIDC identities enforce production governance and separation of duties", async ({
  browser,
  request,
}) => {
  const releaseID = process.env.E2E_GOVERNANCE_RELEASE_ID || "";
  expect(releaseID).toMatch(/^[0-9a-f-]{36}$/);

  const requester = await loginAs(browser, "requester@kupilot.local");
  await expect(requester.page.getByText("生产审批")).toBeVisible();
  const windowResponse = requester.page.waitForResponse(
    (response) =>
      response.url().endsWith(`/releases/${releaseID}/window`) &&
      response.request().method() === "PUT",
  );
  await requester.page.getByRole("button", { name: "设置 1 小时窗口" }).click();
  expect((await windowResponse).status()).toBe(200);
  await requester.context.close();

  const verifier = await loginAs(browser, "verifier@kupilot.local");
  expect((await clickAndWait(verifier.page, "验证通过", /test-verifications$/)).status()).toBe(201);
  await verifier.context.close();

  const requesterSubmit = await loginAs(browser, "requester@kupilot.local");
  expect((await clickAndWait(requesterSubmit.page, "提交发布", /\/submit$/)).status()).toBe(200);
  const approvalsBeforeChange = await request.get(`${api}/approvals`, {
    headers: { Authorization: `Bearer ${requesterSubmit.token}` },
  });
  expect(approvalsBeforeChange.status()).toBe(200);
  const oldApprovalID = (await approvalsBeforeChange.json()).data.items.find(
    (item: { release_id: string; status: string }) =>
      item.release_id === releaseID && item.status === "pending",
  )?.id;
  expect(oldApprovalID).toMatch(/^[0-9a-f-]{36}$/);

  const changedWindow = requesterSubmit.page.waitForResponse(
    (response) =>
      response.url().endsWith(`/releases/${releaseID}/window`) &&
      response.request().method() === "PUT",
  );
  await requesterSubmit.page.getByRole("button", { name: "设置 1 小时窗口" }).click();
  expect((await changedWindow).status()).toBe(200);
  await requesterSubmit.context.close();

  const staleApprover = await loginAs(browser, "approver@kupilot.local");
  const staleDecision = await request.post(`${api}/approvals/${oldApprovalID}/decision`, {
    headers: {
      Authorization: `Bearer ${staleApprover.token}`,
      "Content-Type": "application/json",
      "Idempotency-Key": crypto.randomUUID(),
    },
    data: { decision: "approved", comment: "stale snapshot must fail" },
  });
  expect(staleDecision.status()).toBe(412);
  await staleApprover.context.close();

  const reVerifier = await loginAs(browser, "verifier@kupilot.local");
  expect((await clickAndWait(reVerifier.page, "验证通过", /test-verifications$/)).status()).toBe(201);
  await reVerifier.context.close();

  const reRequester = await loginAs(browser, "requester@kupilot.local");
  expect((await clickAndWait(reRequester.page, "提交发布", /\/submit$/)).status()).toBe(200);
  const approvals = await request.get(`${api}/approvals`, {
    headers: { Authorization: `Bearer ${reRequester.token}` },
  });
  const approvalID = (await approvals.json()).data.items.find(
    (item: { release_id: string; status: string }) =>
      item.release_id === releaseID && item.status === "pending",
  )?.id;
  expect(approvalID).toMatch(/^[0-9a-f-]{36}$/);
  const selfApproval = await request.post(`${api}/approvals/${approvalID}/decision`, {
    headers: {
      Authorization: `Bearer ${reRequester.token}`,
      "Content-Type": "application/json",
      "Idempotency-Key": crypto.randomUUID(),
    },
    data: { decision: "approved", comment: "self approval must fail" },
  });
  expect(selfApproval.status()).toBe(412);
  await reRequester.context.close();

  const developer = await loginAs(browser, "developer@kupilot.local");
  await expect(developer.page.getByRole("button", { name: "执行发布" })).toHaveCount(0);
  await expect(developer.page.getByRole("button", { name: "验证通过" })).toHaveCount(0);
  await expect(developer.page.getByRole("button", { name: "批准" })).toHaveCount(0);
  const developerMutation = await request.post(`${api}/releases/${releaseID}/execute`, {
    headers: {
      Authorization: `Bearer ${developer.token}`,
      "Content-Type": "application/json",
      "Idempotency-Key": crypto.randomUUID(),
    },
    data: {},
  });
  expect(developerMutation.status()).toBe(403);
  await developer.context.close();

  const approver = await loginAs(browser, "approver@kupilot.local");
  expect((await clickAndWait(approver.page, "批准", /\/decision$/)).status()).toBe(200);
  await approver.context.close();

  const requesterExecute = await loginAs(browser, "requester@kupilot.local");
  const selfExecution = await request.post(`${api}/releases/${releaseID}/execute`, {
    headers: {
      Authorization: `Bearer ${requesterExecute.token}`,
      "Content-Type": "application/json",
      "Idempotency-Key": crypto.randomUUID(),
    },
    data: {},
  });
  expect(selfExecution.status()).toBe(412);
  await requesterExecute.context.close();

  const executor = await loginAs(browser, "executor@kupilot.local");
  expect((await clickAndWait(executor.page, "执行发布", /\/execute$/)).status()).toBe(200);
  await expect(executor.page.getByText("deploying", { exact: true }).first()).toBeVisible();
  await executor.context.close();
});
