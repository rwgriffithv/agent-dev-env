#!/usr/bin/env node
// Build the Go fixture and browser cache before Playwright's web-server
// timeout starts, then launch the project-local Playwright CLI.
import { spawn, spawnSync } from "node:child_process";
import fs from "node:fs";
import net from "node:net";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { ensureChromium } from "./playwright-browsers.mjs";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const remoteRoot = path.resolve(root, "..");
process.chdir(root);

const port = 18080;
const output = path.join(root, ".cache", "e2e-server");
const playwrightCli = path.join(
  root,
  "node_modules",
  ".bin",
  process.platform === "win32" ? "playwright.cmd" : "playwright",
);

function fail(message) {
  console.error(`[e2e] ${message}`);
  process.exit(1);
}

function usage() {
  console.log("Usage: node scripts/run-e2e.mjs [--ui]");
}

const cliArgs = process.argv.slice(2);
let ui = false;
for (const arg of cliArgs) {
  if (arg === "--ui") {
    ui = true;
  } else if (arg === "-h" || arg === "--help") {
    usage();
    process.exit(0);
  } else {
    fail(`unknown argument: ${arg}; usage: node scripts/run-e2e.mjs [--ui]`);
  }
}

function portInUse(target) {
  return new Promise((resolve) => {
    const socket = net.connect({ host: "127.0.0.1", port: target });
    let settled = false;
    const finish = (inUse) => {
      if (settled) return;
      settled = true;
      socket.destroy();
      resolve(inUse);
    };
    socket.setTimeout(250, () => finish(false));
    socket.once("connect", () => finish(true));
    socket.once("error", () => finish(false));
  });
}

if (await portInUse(port)) {
  fail(`port ${port} is already in use; stop that process before running remote-dev E2E`);
}

fs.mkdirSync(path.dirname(output), { recursive: true });
console.log("[e2e] building the Go fixture...");
const build = spawnSync(
  "go",
  ["build", "-tags", "e2e", "-o", output, "./cmd/e2e-server"],
  { cwd: remoteRoot, env: process.env, stdio: "inherit" },
);
if (build.error) fail(`Go fixture build failed: ${build.error.message}`);
if (build.status !== 0) fail(`Go fixture build failed (exit ${build.status ?? "unknown"})`);

await ensureChromium();

if (!fs.existsSync(playwrightCli)) {
  fail(`Playwright CLI not found at ${playwrightCli}. Run npm ci first.`);
}

const args = ui ? ["test", "--ui"] : ["test"];
const child = spawn(playwrightCli, args, {
  cwd: root,
  env: process.env,
  stdio: "inherit",
});

for (const signal of ["SIGINT", "SIGTERM"]) {
  process.on(signal, () => {
    if (child.exitCode === null) child.kill(signal);
  });
}
child.on("error", (error) => fail(`failed to start Playwright: ${error.message}`));
child.on("exit", (code, signal) => {
  if (signal) process.kill(process.pid, signal);
  else process.exit(code ?? 1);
});
