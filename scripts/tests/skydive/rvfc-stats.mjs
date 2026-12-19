#!/usr/bin/env node
// Measures requestVideoFrameCallback frame delivery on the reference host's
// <video> element for a bounded duration (endurance / continuity evidence).
// Usage: node scripts/tests/skydive/rvfc-stats.mjs [--duration-ms 12000] [--cdp URL] [--out file.json]

import fs from 'node:fs';
import path from 'node:path';
import { CdpClient, DEFAULT_CDP_URL, collectFrameStats } from './lib/cdp.mjs';
import { parseArgs, numberArg } from './lib/args.mjs';

const args = parseArgs();
const baseUrl = args.cdp || DEFAULT_CDP_URL;
const durationMs = Math.max(1000, Math.min(120000, numberArg(args.durationMs, 12000)));

const client = await CdpClient.connect({ baseUrl });
try {
  const stats = await collectFrameStats(client, durationMs);
  const output = { durationRequestedMs: durationMs, ...stats };
  if (args.out) {
    const outPath = path.resolve(String(args.out));
    fs.mkdirSync(path.dirname(outPath), { recursive: true });
    fs.writeFileSync(outPath, JSON.stringify(output, null, 2));
  }
  console.log(JSON.stringify(output, null, 2));
} catch (error) {
  console.error(error && error.message ? error.message : String(error));
  process.exitCode = 1;
} finally {
  client.close();
}
