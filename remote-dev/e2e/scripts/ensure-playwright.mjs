#!/usr/bin/env node
import { ensureChromium } from "./playwright-browsers.mjs";

try {
  const executable = await ensureChromium();
  console.log(`[e2e] Chromium ready at ${executable}`);
} catch (error) {
  console.error(`[e2e] ${error instanceof Error ? error.message : String(error)}`);
  process.exit(1);
}
