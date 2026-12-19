#!/usr/bin/env node
// Queues a click-on-element action using the latest observation, submits the
// action stream, and waits for notifications/action.result to reach the UI.
// Protected-target confirmations are shown by Electron main and must be
// answered by windows/dialog-driver.ps1 while this command waits.
// Usage: node scripts/tests/skydive/click-action.mjs --element-index N [--cdp URL] [--timeout 30000] [--allow-non-ok]

import { CdpClient, DEFAULT_CDP_URL, readUiSnapshot, waitFor } from './lib/cdp.mjs';
import { parseArgs, numberArg } from './lib/args.mjs';

const args = parseArgs();
const baseUrl = args.cdp || DEFAULT_CDP_URL;
const timeoutMs = numberArg(args.timeout, 30000);
const elementIndex = args.elementIndex !== undefined ? args.elementIndex : args._[0];
if (elementIndex === undefined || !/^\d+$/.test(String(elementIndex))) {
  console.error('Usage: click-action.mjs --element-index <integer> [--cdp URL] [--timeout ms]');
  process.exit(2);
}

const client = await CdpClient.connect({ baseUrl });
try {
  const formError = await client.evaluate(`(() => {
    const typeEl = document.querySelector('#action-type');
    if (typeEl.value !== 'click') {
      typeEl.value = 'click';
      typeEl.dispatchEvent(new Event('change', { bubbles: true }));
    }
    const kindEl = document.querySelector('#action-target-kind');
    kindEl.value = 'element';
    kindEl.dispatchEvent(new Event('change', { bubbles: true }));
    const idxEl = document.querySelector('#action-element-index');
    idxEl.value = ${JSON.stringify(String(elementIndex))};
    idxEl.dispatchEvent(new Event('input', { bubbles: true }));
    idxEl.dispatchEvent(new Event('change', { bubbles: true }));
    document.querySelector('#action-add-queue').click();
    return document.querySelector('#action-form-error').textContent.trim();
  })()`);

  const afterQueue = await waitFor(
    async () => {
      const current = await readUiSnapshot(client);
      if (Number(current.action.queueCount) > 0 && current.action.submitDisabled === false) {
        return current;
      }
      return null;
    },
    { timeoutMs: Math.min(timeoutMs, 5000), intervalMs: 100, label: 'action queued' },
  );

  await client.evaluate(`(() => {
    document.querySelector('#action-submit').click();
    return 'submitted';
  })()`);

  const finalSnapshot = await waitFor(
    async () => {
      const current = await readUiSnapshot(client);
      const results = current.action.results || [];
      const finished = results.find((row) => row[4] && row[4] !== 'accepted');
      if (finished) return current;
      if (current.action.error) return current;
      return null;
    },
    { timeoutMs, intervalMs: 250, label: 'action result' },
  );

  const rows = finalSnapshot.action.results || [];
  const last = rows.length > 0 ? rows[rows.length - 1] : null;
  const ok = Boolean(last && last[4] === 'ok' && last[5] === 'delivered');
  console.log(
    JSON.stringify(
      {
        ok,
        formError,
        queued: {
          queueCount: afterQueue.action.queueCount,
          streamStatus: afterQueue.action.streamStatus,
          streamNote: afterQueue.action.streamNote,
        },
        action: finalSnapshot.action,
        session: {
          phase: finalSnapshot.session.phase,
          media: finalSnapshot.session.media,
          execution: finalSnapshot.session.execution,
          revision: finalSnapshot.session.revision,
        },
      },
      null,
      2,
    ),
  );
  if (!ok && !args.allowNonOk) {
    process.exitCode = 3;
  }
} catch (error) {
  console.error(error && error.message ? error.message : String(error));
  process.exitCode = 1;
} finally {
  client.close();
}
