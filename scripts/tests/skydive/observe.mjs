#!/usr/bin/env node
// Runs observe for a window handle and prints the resulting observation.
// Usage: node scripts/tests/skydive/observe.mjs --window-id <hwnd> [--cdp URL] [--timeout 20000]

import { CdpClient, DEFAULT_CDP_URL, readUiSnapshot, waitFor } from './lib/cdp.mjs';
import { parseArgs, numberArg } from './lib/args.mjs';

const args = parseArgs();
const baseUrl = args.cdp || DEFAULT_CDP_URL;
const timeoutMs = numberArg(args.timeout, 20000);
const windowId = args.windowId !== undefined ? args.windowId : args._[0];
if (windowId === undefined || !/^\d+$/.test(String(windowId))) {
  console.error('Usage: observe.mjs --window-id <integer hwnd> [--cdp URL] [--timeout ms]');
  process.exit(2);
}

const client = await CdpClient.connect({ baseUrl });
try {
  await client.evaluate(`(() => {
    const input = document.querySelector('#observe-window-id');
    input.value = ${JSON.stringify(String(windowId))};
    input.dispatchEvent(new Event('input', { bubbles: true }));
    const button = document.querySelector('#observe-submit');
    if (!button || button.disabled) throw new Error('observe-submit is disabled');
    button.click();
    return 'submitted';
  })()`);

  const outcome = await waitFor(
    async () => {
      const current = await readUiSnapshot(client);
      if (current.observe.error) {
        return { failed: true, snapshot: current };
      }
      if ((current.observe.summary || '').includes('observe OK')) {
        return { failed: false, snapshot: current };
      }
      return null;
    },
    { timeoutMs, intervalMs: 300, label: 'observe result' },
  );

  console.log(JSON.stringify({ ok: !outcome.failed, observe: outcome.snapshot.observe }, null, 2));
  if (outcome.failed) {
    process.exitCode = 3;
  }
} catch (error) {
  console.error(error && error.message ? error.message : String(error));
  process.exitCode = 1;
} finally {
  client.close();
}
