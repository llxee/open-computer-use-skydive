#!/usr/bin/env node
// Clicks "Start session" and waits for the runtime session to become attached.
// Usage: node scripts/tests/skydive/session-start.mjs [--cdp URL] [--timeout 15000]

import { CdpClient, DEFAULT_CDP_URL, readUiSnapshot, waitFor } from './lib/cdp.mjs';
import { parseArgs, numberArg } from './lib/args.mjs';

const args = parseArgs();
const baseUrl = args.cdp || DEFAULT_CDP_URL;
const timeoutMs = numberArg(args.timeout, 15000);

const client = await CdpClient.connect({ baseUrl });
try {
  await waitFor(
    async () => {
      const snapshot = await readUiSnapshot(client);
      return snapshot.session.startDisabled === false;
    },
    { timeoutMs, label: 'session-start enabled' },
  );
  await client.evaluate(`(() => {
    document.querySelector('#session-start').click();
    return 'clicked';
  })()`);

  const snapshot = await waitFor(
    async () => {
      const current = await readUiSnapshot(client);
      const phase = (current.session.phase || '').trim();
      const id = (current.session.id || '').trim();
      if ((phase === 'attached' || phase === 'active') && id && id !== '—') {
        return current;
      }
      return null;
    },
    { timeoutMs, intervalMs: 300, label: 'session attached' },
  );

  console.log(JSON.stringify({ snapshot }, null, 2));
} catch (error) {
  console.error(error && error.message ? error.message : String(error));
  process.exitCode = 1;
} finally {
  client.close();
}
