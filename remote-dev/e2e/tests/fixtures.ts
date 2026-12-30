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

export async function waitForTerminalReady(page: Page): Promise<void> {
  await expect(page.locator("#status-text")).toHaveText("Connected");
  await expect(page.locator("#overlay")).toBeHidden();
}

export async function terminalText(page: Page): Promise<string> {
  return page.evaluate(() => {
    type Terminal = {
      buffer: {
        active: {
          length: number;
          getLine: (index: number) => { translateToString: (trimRight?: boolean) => string } | undefined;
        };
      };
    };
    const term = (window as unknown as { RemoteDev?: { term?: Terminal } }).RemoteDev?.term;
    if (!term) return "";
    const lines: string[] = [];
    for (let index = 0; index < term.buffer.active.length; index += 1) {
      const line = term.buffer.active.getLine(index);
      if (line) lines.push(line.translateToString(true));
    }
    return lines.join("\n");
  });
}
