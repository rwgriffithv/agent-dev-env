import { expect, test, type Page } from "@playwright/test";
import { signIn, terminalText, waitForTerminalReady } from "./fixtures";

async function runCommand(page: Page, command: string): Promise<void> {
  const textarea = page.locator(".xterm-helper-textarea");
  await textarea.focus();
  await page.keyboard.type(command);
  await page.keyboard.press("Enter");
}

test("real terminal runs shell commands through tmux", async ({ page }) => {
  await signIn(page);
  await waitForTerminalReady(page);

  await runCommand(page, "printf 'LIVE_TMUX:%s\\n' \"${TMUX:+tmux}\"");
  await expect.poll(() => terminalText(page)).toContain("LIVE_TMUX:tmux");
});

test("tmux session survives a browser reload", async ({ page }) => {
  await signIn(page);
  await waitForTerminalReady(page);

  await runCommand(
    page,
    "export REMOTE_DEV_E2E_PERSIST=kept && printf 'LIVE_SET:%s\\n' \"$REMOTE_DEV_E2E_PERSIST\"",
  );
  await expect.poll(() => terminalText(page)).toContain("LIVE_SET:kept");

  await page.reload();
  await waitForTerminalReady(page);
  await runCommand(page, "printf 'LIVE_PERSIST:%s\\n' \"$REMOTE_DEV_E2E_PERSIST\"");
  await expect.poll(() => terminalText(page)).toContain("LIVE_PERSIST:kept");
});
