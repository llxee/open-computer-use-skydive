#!/usr/bin/env node
// Reports SDP candidate/ICE evidence for RTCPeerConnections captured by the
// hook installed in connect-negotiate.mjs (or lib/cdp.mjs installPeerConnectionCapture).
// With --out-dir, writes full local/remote SDP text and a JSON summary there.
// Usage: node scripts/tests/skydive/sdp-evidence.mjs [--cdp URL] [--out-dir DIR]

import fs from 'node:fs';
import path from 'node:path';
import {
  CdpClient,
  DEFAULT_CDP_URL,
  buildSdpSummary,
  collectSdpEvidence,
} from './lib/cdp.mjs';
import { parseArgs } from './lib/args.mjs';

const args = parseArgs();
const baseUrl = args.cdp || DEFAULT_CDP_URL;

const client = await CdpClient.connect({ baseUrl });
try {
  const raw = await collectSdpEvidence(client);
  const summary = buildSdpSummary(raw);
  if (args.outDir) {
    const outDir = path.resolve(String(args.outDir));
    fs.mkdirSync(outDir, { recursive: true });
    for (const pc of raw.pcs || []) {
      if (pc.localSdp) {
        fs.writeFileSync(path.join(outDir, `sdp-${pc.index}.local.txt`), pc.localSdp);
      }
      if (pc.remoteSdp) {
        fs.writeFileSync(path.join(outDir, `sdp-${pc.index}.remote.txt`), pc.remoteSdp);
      }
    }
    fs.writeFileSync(path.join(outDir, 's1-sdp-evidence.json'), JSON.stringify(summary, null, 2));
  }
  console.log(JSON.stringify(summary, null, 2));
} catch (error) {
  console.error(error && error.message ? error.message : String(error));
  process.exitCode = 1;
} finally {
  client.close();
}
