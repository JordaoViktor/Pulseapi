import { expect, test, type APIRequestContext } from "@playwright/test";

const ADMIN_EMAIL = process.env.E2E_ADMIN_EMAIL ?? "admin@example.test";
const ADMIN_PASSWORD = process.env.E2E_ADMIN_PASSWORD ?? "";
const DEMO_TARGETS = process.env.E2E_DEMO_TARGETS_URL ?? "http://localhost:9100";
const MAILPIT = process.env.E2E_MAILPIT_URL ?? "http://localhost:8025";

interface MailpitMessage {
  Subject: string;
  To: { Address: string; Name: string }[];
}

async function mailpitMessages(request: APIRequestContext): Promise<MailpitMessage[]> {
  const res = await request.get(`${MAILPIT}/api/v1/messages?limit=100`);
  if (!res.ok()) return [];
  const body = (await res.json()) as { messages?: MailpitMessage[] };
  return body.messages ?? [];
}

async function waitForEmail(
  request: APIRequestContext,
  predicate: (m: MailpitMessage) => boolean,
  timeoutMs = 30_000,
): Promise<MailpitMessage[]> {
  const deadline = Date.now() + timeoutMs;
  let matched: MailpitMessage[] = [];
  while (Date.now() < deadline) {
    const messages = await mailpitMessages(request);
    matched = messages.filter(predicate);
    if (matched.length > 0) return matched;
    await new Promise((r) => setTimeout(r, 500));
  }
  return matched;
}

test.describe.configure({ mode: "serial" });

test("unauthenticated dashboard access redirects to login", async ({ browser }) => {
  const context = await browser.newContext();
  const page = await context.newPage();
  await page.goto("/monitors");
  await expect(page).toHaveURL(/\/login/, { timeout: 20_000 });
  await context.close();
});

test("monitor lifecycle, incident alerts, recovery and public status page", async ({ page, request }) => {
  test.skip(!ADMIN_PASSWORD, "Set E2E_ADMIN_PASSWORD (generated in .env) to run E2E tests");

  const unique = Date.now().toString(36);
  const monitorName = `E2E Controllable ${unique}`;
  const statusSlug = `e2e-status-${unique}`;

  // Ensure deterministic healthy demo target behavior.
  const healthy = await request.post(`${DEMO_TARGETS}/control?mode=healthy`);
  expect(healthy.ok()).toBeTruthy();

  await page.goto("/login");
  await page.getByLabel("Email").fill(ADMIN_EMAIL);
  await page.getByLabel("Password").fill(ADMIN_PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL(/\/$/, { timeout: 20_000 });
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();

  // Create a monitor bound to the seeded SMTP (Mailpit) channel.
  await page.goto("/monitors");
  await page.getByRole("button", { name: "New monitor" }).click();
  await page.getByLabel("Name").fill(monitorName);
  await page.getByLabel("URL").fill(`${DEMO_TARGETS.replace("localhost", "demo-targets")}/controllable`);
  await page.getByLabel("Interval (seconds)").fill("5");
  await page.getByLabel("Timeout (ms)").fill("4000");
  await page.getByLabel("Failure threshold").fill("2");
  await page.getByLabel("Recovery threshold").fill("1");
  const channelRow = page.locator("label", { hasText: "Demo Email (Mailpit)" });
  if (await channelRow.count()) {
    const checkbox = channelRow.first().locator('input[type="checkbox"]');
    if (!(await checkbox.isChecked())) await checkbox.check();
  } else {
    // Fallback for stacks without seeded channel: create one through the UI.
    await page.getByRole("button", { name: "Cancel" }).click();
    await page.goto("/alerts");
    await page.getByRole("button", { name: "New channel" }).click();
    await page.getByLabel("Name").fill("E2E Email");
    await page.getByLabel("Recipients").fill("e2e@example.test");
    await page.getByRole("button", { name: "Create channel" }).click();
    await expect(page.getByText("E2E Email")).toBeVisible();
    await page.goto("/monitors");
    await page.getByRole("button", { name: "New monitor" }).click();
    await page.getByLabel("Name").fill(monitorName);
    await page.getByLabel("URL").fill(`${DEMO_TARGETS.replace("localhost", "demo-targets")}/controllable`);
    await page.getByLabel("Interval (seconds)").fill("5");
    await page.getByLabel("Timeout (ms)").fill("4000");
    await page.getByLabel("Failure threshold").fill("2");
    await page.getByLabel("Recovery threshold").fill("1");
    await page.locator("label", { hasText: "E2E Email" }).locator('input[type="checkbox"]').check();
  }
  await page.getByRole("button", { name: "Create monitor" }).click();
  await expect(page.getByRole("link", { name: monitorName })).toBeVisible();

  // Open detail and wait for a successful scheduled probe.
  await page.getByRole("link", { name: monitorName }).click();
  await expect(page.getByRole("heading", { name: monitorName })).toBeVisible();
  await expect(page.getByText("Success").first()).toBeVisible({ timeout: 30_000 });
  await expect(page.getByText("Operational").first()).toBeVisible({ timeout: 20_000 });

  // Induce outage on the demo target and wait for degraded/down plus an open incident.
  await request.post(`${DEMO_TARGETS}/control?mode=503`);
  await expect(page.getByText(/Degraded|Down/).first()).toBeVisible({ timeout: 35_000 });
  await expect(page.getByText("Open").first()).toBeVisible({ timeout: 35_000 });

  // Opening notification arrives in Mailpit exactly once for this monitor.
  const opening = await waitForEmail(
    request,
    (m) => m.Subject.includes("[DOWN]") && m.Subject.includes(monitorName),
    35_000,
  );
  expect(opening.length).toBeGreaterThan(0);
  expect(opening[0].To.some((t) => t.Address === "demo-oncall@example.test")).toBeTruthy();

  // Another failing check must not produce a second opening email.
  await page.waitForTimeout(6500);
  const stillOne = (await mailpitMessages(request)).filter(
    (m) => m.Subject.includes("[DOWN]") && m.Subject.includes(monitorName),
  );
  expect(stillOne.length).toBe(1);

  // Restore target and wait for recovery + recovery email.
  await request.post(`${DEMO_TARGETS}/control?mode=healthy`);
  await expect(page.getByText("Operational").first()).toBeVisible({ timeout: 35_000 });
  const resolved = await waitForEmail(
    request,
    (m) => m.Subject.includes("[RESOLVED]") && m.Subject.includes(monitorName),
    35_000,
  );
  expect(resolved.length).toBeGreaterThan(0);

  // Pause and resume through the UI.
  await page.getByRole("button", { name: "Pause" }).click();
  await expect(page.getByText("Paused").first()).toBeVisible({ timeout: 15_000 });
  await page.getByRole("button", { name: "Resume" }).click();
  await expect(page.getByText("Operational").first()).toBeVisible({ timeout: 30_000 });

  // Publish a sanitized public status page for this monitor.
  await page.goto("/settings/status-page");
  await page.getByLabel("Slug").fill(statusSlug);
  await page.getByLabel("Title").fill("E2E Status");
  const publishSwitch = page.getByRole("switch", { name: "Publish status page" });
  const isPublished = await publishSwitch.getAttribute("aria-checked");
  if (isPublished !== "true") {
    await publishSwitch.click();
  }
  const monitorCheckbox = page.getByRole("checkbox", { name: new RegExp(monitorName) });
  await monitorCheckbox.check();
  const monitorRow = monitorCheckbox.locator("xpath=ancestor::div[contains(@class,'rounded-md')][1]");
  await monitorRow.locator('input[placeholder="Public label"]').fill("E2E Public API");
  await page.getByRole("button", { name: "Save status page" }).click();
  await expect(page.getByText(`Published at /status/${statusSlug}`)).toBeVisible({ timeout: 15_000 });

  // Verify the public page is sanitized: label visible, no URL/host/raw target data.
  await page.goto(`/status/${statusSlug}`);
  await expect(page.getByRole("heading", { name: "E2E Status" })).toBeVisible();
  await expect(page.getByText("E2E Public API").first()).toBeVisible();
  const publicBody = await page.locator("body").innerText();
  expect(publicBody).not.toContain("demo-targets");
  expect(publicBody).not.toContain("http://");
  expect(publicBody).not.toContain(monitorName);

  // Responsive mobile layout on the dashboard.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
  await expect(page.getByRole("navigation", { name: "Mobile navigation" })).toBeVisible();
});
