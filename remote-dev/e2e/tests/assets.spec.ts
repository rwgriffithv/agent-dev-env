import { expect, test, type Page } from "@playwright/test";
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

test("OSC 52 writes clipboard text through the shared path", async ({ page }) => {
  await signIn(page);
  await page.evaluate(() => {
    const target = window as unknown as { __oscCopied: string[] };
    const copied: string[] = [];
    target.__oscCopied = copied;
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: {
        writeText: (text: string) => {
          copied.push(text);
          return Promise.resolve();
        },
      },
    });
  });
  const copied = () =>
    page.evaluate(() => (window as unknown as { __oscCopied?: string[] }).__oscCopied ?? []);

  await page.evaluate(() => {
    const remote = (window as unknown as {
      RemoteDev: { term: { write: (data: string) => void } };
    }).RemoteDev;
    remote.term.write("\u001b]52;c;aG");
    remote.term.write("k=\u001b\\");
  });
  await expect.poll(copied).toEqual(["hi"]);

  await page.evaluate(() => {
    const remote = (window as unknown as {
      RemoteDev: { term: { write: (data: string) => void } };
    }).RemoteDev;
    remote.term.write(
      "\u001b]52;p;aGk=\u0007\u001b]52;c;!!!\u0007\u001b]52;c;eW8=\u0007",
    );
  });
  await expect.poll(copied).toEqual(["hi", "yo"]);

  const rendered = await page.evaluate(() => {
    const term = (window as unknown as {
      RemoteDev: {
        term: {
          buffer: {
            active: {
              length: number;
              getLine: (index: number) => { translateToString: (trimRight?: boolean) => string } | undefined;
            };
          };
        };
      };
    }).RemoteDev.term;
    const lines: string[] = [];
    for (let index = 0; index < term.buffer.active.length; index += 1) {
      const line = term.buffer.active.getLine(index);
      if (line) lines.push(line.translateToString(true));
    }
    return lines.join("\n");
  });
  expect(rendered).not.toContain("aGk=");
  expect(rendered).not.toContain("eW8=");
  expect(rendered).not.toContain("]52;");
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
  expect(labels).not.toContain("tmux");
  await expect(page.locator('#keybar [data-key="tmux"]')).toHaveCount(0);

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

test("the Voice toggle lives in the top-left header cluster", async ({ page }) => {
  await signIn(page);
  await expect(page.locator(".topbar-start > #voice-toggle")).toHaveCount(1);
  await expect(page.locator(".topbar-start > .brand + #voice-toggle")).toHaveCount(1);
  await expect(page.locator(".topbar-actions #voice-toggle")).toHaveCount(0);
});

test.describe("mobile key bar", () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });

  const measureLayout = (page: Page) =>
    page.evaluate(() => {
      const remote = (window as unknown as {
        RemoteDev: { term: { rows: number; cols: number } };
      }).RemoteDev;
      const wrap = document.getElementById("terminal-wrap")!.getBoundingClientRect();
      const bar = document.getElementById("keybar")!.getBoundingClientRect();
      const screen = document.querySelector("#terminal .xterm-screen")!.getBoundingClientRect();
      return {
        rows: remote.term.rows,
        cols: remote.term.cols,
        wrapHeight: wrap.height,
        barHeight: bar.height,
        screenHeight: screen.height,
      };
    });

  test("touch key-bar taps preserve focus and the keyboard key toggles it", async ({ page }) => {
    await signIn(page);
    await expect(page.locator("#keybar")).toBeVisible();
    // Wait for the fixture's terminal-start failure so the initial connect
    // handler's focus call has finished before measuring focus behavior.
    await expect(page.locator("#overlay-text")).toContainText("terminal could not be started");
    const textarea = page.locator(".xterm-helper-textarea");
    await page.evaluate(() => {
      const remote = (window as unknown as {
        RemoteDev: {
          term: { textarea: HTMLTextAreaElement };
          sendKey: (payload: string) => void;
          sentKeyPayloads?: string[];
        };
      }).RemoteDev;
      remote.term.textarea.blur();
      remote.sentKeyPayloads = [];
      remote.sendKey = (payload: string) => {
        remote.sentKeyPayloads?.push(payload);
      };
    });
    await expect(textarea).not.toBeFocused();

    await page.locator('#keybar [data-key="esc"]').tap();
    await expect(textarea).not.toBeFocused();
    expect(
      await page.evaluate(
        () =>
          (window as unknown as { RemoteDev: { sentKeyPayloads?: string[] } }).RemoteDev
            .sentKeyPayloads,
      ),
    ).toEqual(["\u001b"]);

    await textarea.focus();
    await expect(textarea).toBeFocused();
    await page.locator('#keybar [data-key="tab"]').tap();
    await expect(textarea).toBeFocused();
    expect(
      await page.evaluate(
        () =>
          (window as unknown as { RemoteDev: { sentKeyPayloads?: string[] } }).RemoteDev
            .sentKeyPayloads,
      ),
    ).toEqual(["\u001b", "\t"]);

    await page.locator('#keybar [data-action="keyboard"]').tap();
    await expect(textarea).not.toBeFocused();
    await page.locator('#keybar [data-action="keyboard"]').tap();
    await expect(textarea).toBeFocused();
  });

  test("keyboard activation of a key-bar key refocuses the terminal", async ({ page }) => {
    await signIn(page);
    await expect(page.locator("#overlay-text")).toContainText("terminal could not be started");
    const textarea = page.locator(".xterm-helper-textarea");
    await page.evaluate(() => {
      const remote = (window as unknown as {
        RemoteDev: {
          term: { textarea: HTMLTextAreaElement };
          sendKey: (payload: string) => void;
          sentKeyPayloads?: string[];
        };
      }).RemoteDev;
      remote.term.textarea.blur();
      remote.sentKeyPayloads = [];
      remote.sendKey = (payload: string) => {
        remote.sentKeyPayloads?.push(payload);
      };
    });
    const esc = page.locator('#keybar [data-key="esc"]');
    await esc.focus();
    await expect(esc).toBeFocused();
    await expect(textarea).not.toBeFocused();

    await page.keyboard.press("Enter");
    await expect(textarea).toBeFocused();
    expect(
      await page.evaluate(
        () =>
          (window as unknown as { RemoteDev: { sentKeyPayloads?: string[] } }).RemoteDev
            .sentKeyPayloads,
      ),
    ).toEqual(["\u001b"]);
  });

  test("the paste prompt fallback focuses the terminal on touch", async ({ page }) => {
    await signIn(page);
    await expect(page.locator("#overlay-text")).toContainText("terminal could not be started");
    const textarea = page.locator(".xterm-helper-textarea");
    await page.evaluate(() => {
      const remote = (window as unknown as {
        RemoteDev: {
          term: { textarea: HTMLTextAreaElement };
          pasteText?: (text: string) => void;
          pastedText?: string[];
        };
      }).RemoteDev;
      remote.term.textarea.blur();
      remote.pastedText = [];
      remote.pasteText = (text: string) => {
        remote.pastedText?.push(text);
      };
      Object.defineProperty(navigator, "clipboard", {
        value: undefined,
        configurable: true,
      });
      window.prompt = () => "pasted";
    });
    await expect(textarea).not.toBeFocused();

    await page.locator('#keybar [data-action="paste"]').tap();
    await expect(textarea).toBeFocused();
    expect(
      await page.evaluate(
        () =>
          (window as unknown as { RemoteDev: { pastedText?: string[] } }).RemoteDev
            .pastedText,
      ),
    ).toEqual(["pasted"]);
  });

  test("a stored hidden key-bar preference refits on startup", async ({ page }) => {
    await page.addInitScript(() => {
      window.localStorage.setItem("rd-keybar", "hidden");
    });
    await signIn(page);
    const toggle = page.getByRole("button", { name: "Toggle key bar" });
    const keybar = page.locator("#keybar");
    await expect(keybar).toBeHidden();
    const hidden = await measureLayout(page);
    expect(hidden.barHeight).toBe(0);
    expect(hidden.screenHeight).toBeLessThanOrEqual(hidden.wrapHeight);

    await toggle.tap();
    await expect(keybar).toBeVisible();
    const shown = await measureLayout(page);
    expect(shown.rows).toBeLessThan(hidden.rows);
    expect(shown.screenHeight).toBeLessThan(hidden.screenHeight);
    expect(shown.screenHeight).toBeLessThanOrEqual(shown.wrapHeight);
  });

  test("toggling the key bar refits the terminal", async ({ page }) => {
    await signIn(page);
    const toggle = page.getByRole("button", { name: "Toggle key bar" });
    const keybar = page.locator("#keybar");
    await expect(keybar).toBeVisible();
    const measure = () => measureLayout(page);

    const shown = await measure();
    expect(shown.barHeight).toBeGreaterThan(0);
    expect(shown.screenHeight).toBeLessThanOrEqual(shown.wrapHeight);

    await toggle.tap();
    await expect(keybar).toBeHidden();
    const hidden = await measure();
    expect(hidden.barHeight).toBe(0);
    expect(hidden.rows).toBeGreaterThan(shown.rows);
    expect(hidden.screenHeight).toBeGreaterThan(shown.screenHeight);
    expect(hidden.screenHeight).toBeLessThanOrEqual(hidden.wrapHeight);

    await toggle.tap();
    await expect(keybar).toBeVisible();
    const restored = await measure();
    expect(restored.rows).toBe(shown.rows);
    expect(restored.screenHeight).toBe(shown.screenHeight);
  });
});

test.describe("narrow desktop key bar", () => {
  // A fine pointer with a narrow viewport is the regression case: the key bar
  // must keep one row and scroll horizontally instead of wrapping.
  test.use({ viewport: { width: 360, height: 800 } });

  test("keys stay on one row and scroll horizontally", async ({ page }) => {
    // Desktop starts with the key bar hidden; show it through the stored
    // preference so the layout is measured as a user would see it.
    await page.addInitScript(() => {
      window.localStorage.setItem("rd-keybar", "shown");
    });
    await signIn(page);
    const keybar = page.locator("#keybar");
    await expect(keybar).toBeVisible();

    const layout = await keybar.evaluate((element) => {
      const style = getComputedStyle(element);
      const buttons = Array.from(element.querySelectorAll("button"));
      return {
        flexWrap: style.flexWrap,
        overflowX: style.overflowX,
        clientWidth: element.clientWidth,
        scrollWidth: element.scrollWidth,
        rows: new Set(
          buttons.map((button) => Math.round(button.getBoundingClientRect().top)),
        ).size,
      };
    });
    expect(layout.flexWrap).toBe("nowrap");
    expect(layout.overflowX).toBe("auto");
    expect(layout.rows).toBe(1);
    expect(layout.scrollWidth).toBeGreaterThan(layout.clientWidth);

    const lastKeyReachable = await keybar.evaluate((element) => {
      element.scrollLeft = element.scrollWidth;
      const bar = element.getBoundingClientRect();
      const buttons = Array.from(element.querySelectorAll("button"));
      const last = buttons[buttons.length - 1].getBoundingClientRect();
      return element.scrollLeft > 0 && last.right <= bar.right + 1 && last.left >= bar.left - 1;
    });
    expect(lastKeyReachable).toBe(true);
  });
});
