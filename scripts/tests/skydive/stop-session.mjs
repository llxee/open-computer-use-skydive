#!/usr/bin/env node
// Stops capture (media.stop) and/or ends the session (session.stop) through
// the reference-host renderer, waiting for the UI to reflect each transition.
// Usage: node scripts/tests/skydive/stop-session.mjs [--media] [--session] [--cdp URL] [--timeout 15000]
// With neither flag, both media and session are stopped.

import { CdpClient, DEFAULT_CDP_URL, readUiSnapshot, waitFor } from './lib/cdp.mjs';
import { parseArgs, numberArg } from './lib/args.mjs';

const args = parseArgs();
const baseUrl = args.cdp || DEFAULT_CDP_URL;
const timeoutMs = numberArg(args.timeout, 15000);
const doMedia = Boolean(args.media) || (!args.media && !args.session);
const doSession = Boolean(args.session) || (!args.media && !args.session);

const client = await CdpClient.connect({ baseUrl });
try {
  const result = {};
  if (doMedia) {
    const before = await readUiSnapshot(client);
    if (before.media.stopDisabled === false) {
      await client.evaluate(`(() => {
        document.querySelector('#media-stop').click();
        return 'clicked';
      })()`);
    }
    result.media = await waitFor(
      async () => {
        const current = await readUiSnapshot(client);
        if ((current.media.state || '').trim() === 'stopped') {
          return {
            state: current.media.state,
            error: current.media.error,
            sessionMedia: current.session.media,
            sessionPhase: current.session.phase,
            video: current.videoTrack.video,
          };
        }
        return null;
      },
      { timeoutMs, intervalMs: 300, label: 'media stopped' },
    );
  }
  if (doSession) {
    const before = await readUiSnapshot(client);
    if (before.session.stopDisabled === false) {
      await client.evaluate(`(() => {
        document.querySelector('#session-stop').click();
        return 'clicked';
      })()`);
    }
    result.session = await waitFor(
      async () => {
        const current = await readUiSnapshot(client);
        if ((current.session.phase || '').trim() === 'ended') {
          return {
            phase: current.session.phase,
            media: current.session.media,
            execution: current.session.execution,
            revision: current.session.revision,
            detail: current.session.detail,
            id: current.session.id,
          };
        }
        return null;
      },
      { timeoutMs, intervalMs: 300, label: 'session ended' },
    );
  }
  console.log(JSON.stringify(result, null, 2));
} catch (error) {
  console.error(error && error.message ? error.message : String(error));
  process.exitCode = 1;
} finally {
  client.close();
}
