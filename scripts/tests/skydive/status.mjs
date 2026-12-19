#!/usr/bin/env node
// Print the current Electron reference-host UI snapshot as JSON.
// Usage: node scripts/tests/skydive/status.mjs [--cdp http://127.0.0.1:9222]

import { CdpClient, DEFAULT_CDP_URL, readUiSnapshot } from './lib/cdp.mjs';
import { parseArgs } from './lib/args.mjs';

const args = parseArgs();
const client = await CdpClient.connect({ baseUrl: args.cdp || DEFAULT_CDP_URL });
try {
  const snapshot = await readUiSnapshot(client);
  console.log(JSON.stringify(snapshot, null, 2));
} finally {
  client.close();
}
