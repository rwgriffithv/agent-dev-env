// Playwright resolves its browser cache before the config loads, so the
// wrapper sets PLAYWRIGHT_BROWSERS_PATH and maintains a compatibility marker
// keyed by Playwright version, platform, architecture, and Debian major.
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";

const require = createRequire(import.meta.url);

export const browserCacheDir = path.resolve(".cache/ms-playwright");
export const browserMarkerPath = path.join(browserCacheDir, ".e2e-browser.json");

export function applyBrowserCacheEnv(env = process.env) {
  env.PLAYWRIGHT_BROWSERS_PATH ||= browserCacheDir;
  fs.mkdirSync(env.PLAYWRIGHT_BROWSERS_PATH, { recursive: true });
  return env.PLAYWRIGHT_BROWSERS_PATH;
}

function playwrightVersion() {
  try {
    return require("playwright/package.json").version;
  } catch {
    return "unknown";
  }
}

function debianMajor() {
  try {
    const value = fs.readFileSync("/etc/debian_version", "utf8").trim();
    return value.split(".")[0] || "unknown";
  } catch {
    return "unknown";
  }
}

function expectedMarker() {
  return {
    playwrightVersion: playwrightVersion(),
    platform: process.platform,
    arch: process.arch,
    debianMajor: debianMajor(),
  };
}

function readMarker() {
  try {
    return JSON.parse(fs.readFileSync(browserMarkerPath, "utf8"));
  } catch {
    return null;
  }
}

function markerMatches(marker, expected) {
  return (
    marker !== null &&
    marker.playwrightVersion === expected.playwrightVersion &&
    marker.platform === expected.platform &&
    marker.arch === expected.arch &&
    marker.debianMajor === expected.debianMajor
  );
}

function writeMarker() {
  fs.mkdirSync(path.dirname(browserMarkerPath), { recursive: true });
  fs.writeFileSync(browserMarkerPath, `${JSON.stringify(expectedMarker(), null, 2)}\n`);
}

function installChromium(env) {
  const cli = path.join(
    process.cwd(),
    "node_modules",
    ".bin",
    process.platform === "win32" ? "playwright.cmd" : "playwright",
  );
  if (!fs.existsSync(cli)) {
    throw new Error(
      `Playwright CLI not found at ${cli}. Run npm ci before installing Chromium.`,
    );
  }
  console.log(`[e2e] installing Chromium into ${env.PLAYWRIGHT_BROWSERS_PATH}...`);
  const result = spawnSync(cli, ["install", "chromium"], { env, stdio: "inherit" });
  if (result.error) throw new Error(`Chromium install failed: ${result.error.message}`);
  if (result.status !== 0) {
    throw new Error(`Chromium install failed (exit ${result.status ?? "unknown"}).`);
  }
}

export async function ensureChromium({ install = true } = {}) {
  const env = process.env;
  applyBrowserCacheEnv(env);
  const expected = expectedMarker();
  const { chromium } = await import("playwright");
  const executable = chromium.executablePath();
  const present = typeof executable === "string" && fs.existsSync(executable);
  if (present && markerMatches(readMarker(), expected)) return executable;
  if (!install) {
    throw new Error(
      `Chromium is not installed for this environment in ${env.PLAYWRIGHT_BROWSERS_PATH}. ` +
        "Run npm test (or npm run e2e:install) first.",
    );
  }
  installChromium(env);
  const installed = chromium.executablePath();
  if (typeof installed !== "string" || !fs.existsSync(installed)) {
    throw new Error(`Chromium install completed but ${String(installed)} does not exist.`);
  }
  writeMarker();
  return installed;
}
