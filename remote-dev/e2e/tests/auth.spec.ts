import { expect, test } from "@playwright/test";
import { signIn } from "./fixtures";

test("signed-out root redirects to the login page", async ({ page }) => {
  await page.goto("/");
  await expect(page).toHaveURL(/\/login$/);
  await expect(page).toHaveTitle("Sign in");
  await expect(page.locator("#username")).toBeVisible();
  await expect(page.locator("#password")).toBeVisible();
  await expect(page.locator("h1")).toHaveCount(0);
  await expect(page.locator("body")).not.toContainText(
    /remote dev|remote-dev|workspace|terminal|shell/i,
  );
});

test("login reaches the terminal shell and logout returns to login", async ({ page }) => {
  await signIn(page);

  await expect(page.locator("body.terminal-body")).toBeVisible();
  await expect(page.locator("#terminal")).toHaveAttribute("aria-label", "Remote terminal");
  await expect(page.locator("#voice-toggle")).toHaveCount(1);
  await expect(page.getByRole("button", { name: "Sign out" })).toBeVisible();

  const csrf = await page.locator("body").getAttribute("data-csrf");
  expect(csrf).toMatch(/^[A-Za-z0-9_-]{32,}$/);

  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page).toHaveURL(/\/login$/);
  await expect(page).toHaveTitle("Sign in");
  await page.goto("/");
  await expect(page).toHaveURL(/\/login$/);
  await expect(page).toHaveTitle("Sign in");
});

test("a wrong password stays on the login page", async ({ page }) => {
  await page.goto("/login");
  await page.fill("#username", "dev@example.com");
  await page.fill("#password", "wrong-password");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("alert")).toHaveText(/Invalid username or password/);
  await expect(page).toHaveURL(/\/login$/);
});
