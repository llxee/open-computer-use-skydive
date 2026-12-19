#!/usr/bin/env node
// Installs an RTCPeerConnection capture hook, clicks "Start local negotiation"
// in the renderer, and waits for DataChannel initialize + ping to succeed.
// Usage: node scripts/tests/skydive/connect-negotiate.mjs [--cdp URL] [--timeout 30000]

import {
  CdpClient,
  DEFAULT_CDP_URL,
  installPeerConnectionCapture,
  readUiSnapshot,
  waitFor,
} from './lib/cdp.mjs';
import { parseArgs, numberArg } from './lib/args.mjs';

const args = parseArgs();
const baseUrl = args.cdp || DEFAULT_CDP_URL;
const timeoutMs = numberArg(args.timeout, 30000);

const client = await CdpClient.connect({ baseUrl, timeoutMs: Math.min(timeoutMs, 15000) });
try {
  const hookInstalled = await installPeerConnectionCapture(client);
  if (!hookInstalled) {
    throw new Error('RTCPeerConnection capture hook could not be installed');
  }
  await waitFor(
    async () => {
      const snapshot = await readUiSnapshot(client);
      return snapshot.negotiation.startDisabled === false;
    },
    { timeoutMs, label: 'runtime pipes ready (#start-negotiation enabled)' },
  );

  await client.evaluate(`(() => {
    const button = document.querySelector('#start-negotiation');
    if (!button) throw new Error('start-negotiation button missing');
    button.click();
    return 'clicked';
  })()`);

  const snapshot = await waitFor(
    async () => {
      const current = await readUiSnapshot(client);
      const dc = current.datachannel.state || '';
      const signaling = current.signaling.state || '';
      if (dc.includes('initialize + ping ok')) {
        return current;
      }
      if (signaling.includes('Failed') || dc.includes('protocol error')) {
        throw new Error(`negotiation failed: signaling=${signaling}; datachannel=${dc}`);
      }
      return null;
    },
    { timeoutMs, intervalMs: 400, label: 'DataChannel initialize + ping ok' },
  );

  console.log(JSON.stringify({ hookInstalled, snapshot }, null, 2));
} catch (error) {
  console.error(error && error.message ? error.message : String(error));
  process.exitCode = 1;
} finally {
  client.close();
}
