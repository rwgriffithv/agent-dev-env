import { expect, type Page } from "@playwright/test";

export const FIXTURE_USERNAME = "dev@example.com";
export const FIXTURE_PASSWORD = "a-long-unique-password";

export async function signIn(page: Page): Promise<void> {
  await page.goto("/");
  await expect(page).toHaveURL(/\/login$/);
  await page.fill("#username", FIXTURE_USERNAME);
  await page.fill("#password", FIXTURE_PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL(/\/$/);
  // Wait for the terminal page's synchronous end-of-body scripts to finish
  // before tests touch window.RemoteDev directly.
  await page.waitForLoadState("load");
}
