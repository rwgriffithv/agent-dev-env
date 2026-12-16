import { expect, test } from "@playwright/test";
import { signIn } from "./fixtures";

test("login and terminal pages load their versioned assets", async ({ page }) => {
  await page.goto("/login");
  const loginStyles = page.locator('link[rel="stylesheet"]');
  await expect(loginStyles).toHaveAttribute("href", /^\/static\/app\.css\?v=[0-9a-f]{12}$/);
  const loginCssStatus = await page.evaluate(async () => {
    const href = document.querySelector('link[rel="stylesheet"]')?.getAttribute("href");
    if (!href) return 0;
    return (await fetch(href)).status;
  });
  expect(loginCssStatus).toBe(200);

  await signIn(page);
  const speechScript = page.locator(
    'script[src^="/speech/client/v1/speech-client.js"]',
  );
  await expect(speechScript).toHaveCount(1);
  await expect(speechScript).toHaveAttribute(
    "src",
    /^\/speech\/client\/v1\/speech-client\.js\?v=[0-9a-f]{12}$/,
  );

  const appScript = page.locator('script[src^="/static/app.js"]');
  await expect(appScript).toHaveAttribute("src", /^\/static\/app\.js\?v=[0-9a-f]{12}$/);
  const appScriptStatus = await page.evaluate(async () => {
    const element = document.querySelector('script[src^="/static/app.js"]');
    const src = element?.getAttribute("src");
    if (!src) return 0;
    return (await fetch(src)).status;
  });
  expect(appScriptStatus).toBe(200);
});

test("the keybar Clear button is first and clears Buffer mode", async ({ page }) => {
  await signIn(page);
  const keys = page.locator("#keybar button");
  await expect(keys.first()).toHaveText("Clear");
  await expect(keys.first()).toHaveAttribute("data-action", "clear");
  const labels = await keys.evaluateAll((buttons) =>
    buttons.map((button) => button.textContent?.trim() ?? ""),
  );
  expect(labels.indexOf("Ctrl")).toBeGreaterThan(0);
  expect(labels.indexOf("Alt")).toBeGreaterThan(0);

  await page.locator("#buffer-toggle").click();
  await expect(page.locator("#buffer-toggle")).toHaveAttribute("aria-pressed", "true");
  await page.evaluate(() => {
    const remote = (window as unknown as {
      RemoteDev?: { sendInput?: (text: string) => void };
    }).RemoteDev;
    remote?.sendInput?.("hello");
  });
  await expect(page.locator("#buffer-view")).toHaveText("hello");

  await page.getByRole("button", { name: "Toggle key bar" }).click();
  await expect(page.locator("#keybar")).toBeVisible();
  // The fixture intentionally has no terminal, so its error overlay covers the
  // main area. Dispatch the click to exercise the keybar handler itself; the
  // host checklist covers pointer interaction against the live stack.
  await page.locator('#keybar [data-action="clear"]').dispatchEvent("click");
  await expect(page.locator("#buffer-view")).toHaveText("");
  await expect(page.locator("#buffer-count")).toHaveText("0/8000");
  await expect(page.locator("#buffer-toggle")).toHaveAttribute("aria-pressed", "true");
});
