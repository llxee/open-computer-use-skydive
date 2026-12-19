#!/usr/bin/env node
// Clicks "Start capture" (#media-start) and waits for media.state=streaming.
// The native capture-consent dialog must be answered by an external helper,
// e.g. windows/dialog-driver.ps1 -TargetPid <electron main pid> -Keys '+{TAB}{ENTER}' -HoldMs 500
// Usage: node scripts/tests/skydive/media-start.mjs [--cdp URL] [--timeout 30000] [--no-wait-video]

import { CdpClient, DEFAULT_CDP_URL, readUiSnapshot, waitFor } from './lib/cdp.mjs';
import { parseArgs, numberArg } from './lib/args.mjs';

const args = parseArgs();
const baseUrl = args.cdp || DEFAULT_CDP_URL;
const timeoutMs = numberArg(args.timeout, 30000);
const waitVideo = !args.noWaitVideo;

const client = await CdpClient.connect({ baseUrl });
try {
  await waitFor(
    async () => {
      const snapshot = await readUiSnapshot(client);
      return snapshot.media.startDisabled === false;
    },
    { timeoutMs, label: 'media-start enabled' },
  );
  await client.evaluate(`(() => {
    document.querySelector('#media-start').click();
    return 'clicked';
  })()`);

  const snapshot = await waitFor(
    async () => {
      const current = await readUiSnapshot(client);
      const state = (current.media.state || '').trim();
      if (state === 'streaming') {
        if (!waitVideo) return current;
        const video = current.videoTrack.video;
        if (video && video.width > 0 && video.height > 0) return current;
      }
      if (current.media.error) {
        throw new Error(`media.start error: ${current.media.error}`);
      }
      return null;
    },
    { timeoutMs, intervalMs: 400, label: 'media streaming with video frames' },
  );

  console.log(JSON.stringify({ snapshot }, null, 2));
} catch (error) {
  console.error(error && error.message ? error.message : String(error));
  process.exitCode = 1;
} finally {
  client.close();
}
