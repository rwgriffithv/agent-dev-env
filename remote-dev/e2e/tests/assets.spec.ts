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
