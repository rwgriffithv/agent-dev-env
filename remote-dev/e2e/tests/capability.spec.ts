import { expect, test } from "@playwright/test";
import { signIn } from "./fixtures";

interface CapabilityBody {
  stt?: { token: string; expiresAt: number; maxSessionSeconds: number };
  interrupt?: {
    token: string;
    expiresAt: number;
    phraseProfile: string;
    maxSessionSeconds: number;
  };
  tts?: { token: string; expiresAt: number; maxChars: number; maxRequests: number };
  phrases?: unknown;
  modes: string[];
}

test("a signed-in request without CSRF is rejected", async ({ page }) => {
  await signIn(page);
  const status = await page.evaluate(async () => {
    const response = await fetch("/api/speech/capability", {
      method: "POST",
      credentials: "same-origin",
    });
    return response.status;
  });
  expect(status).toBe(403);
});

test("a valid CSRF token without a session is rejected", async ({ page }) => {
  await page.goto("/login");
  const csrf = await page.locator('input[name="csrf_token"]').inputValue();
  const result = await page.evaluate(async (token) => {
    const response = await fetch("/api/speech/capability", {
      method: "POST",
      credentials: "same-origin",
      headers: { "X-CSRF-Token": token },
    });
    return { status: response.status, cache: response.headers.get("cache-control") };
  }, csrf);
  expect(result.status).toBe(401);
  expect(result.cache).toBe("no-store");
});

test("the BFF returns only short-lived speech capabilities with no-store", async ({ page }) => {
  await signIn(page);
  const result = await page.evaluate(async () => {
    const csrf = document.body.dataset.csrf ?? "";
    const response = await fetch("/api/speech/capability", {
      method: "POST",
      credentials: "same-origin",
      headers: { "X-CSRF-Token": csrf },
    });
    const text = await response.text();
    return {
      status: response.status,
      cache: response.headers.get("cache-control"),
      text,
      body: JSON.parse(text) as {
        stt?: { token: string; expiresAt: number; maxSessionSeconds: number };
        interrupt?: {
          token: string;
          expiresAt: number;
          phraseProfile: string;
          maxSessionSeconds: number;
        };
        tts?: { token: string; expiresAt: number; maxChars: number; maxRequests: number };
        modes: string[];
      },
    };
  });

  expect(result.status).toBe(200);
  expect(result.cache).toBe("no-store");
  const body: CapabilityBody = result.body;
  expect(body.modes).toEqual(["stt", "interrupt"]);
  expect(body.phrases).toBeUndefined();
  expect(body.stt).toMatchObject({ token: "capability-speech_stt", maxSessionSeconds: 600 });
  expect(body.interrupt).toMatchObject({
    token: "capability-speech_interrupt",
    phraseProfile: "interrupt",
    maxSessionSeconds: 600,
  });
  expect(body.tts).toMatchObject({
    token: "capability-speech_tts",
    maxChars: 1000,
    maxRequests: 100,
  });
  for (const capability of [body.stt, body.interrupt, body.tts]) {
    expect(capability?.expiresAt ?? 0).toBeGreaterThan(Math.floor(Date.now() / 1000));
  }

  expect(result.text).not.toContain("e2e-management-token");
  expect(result.text).not.toContain("management");
  expect(result.text).not.toContain("session-");
});
