#!/usr/bin/env node
// Samples pixels from the reference host's <video> element (decoded H.264)
// and reports per-rect color/luminance statistics. Rectangles are given as
// label:x,y,w,h. By default coordinates are physical primary-display pixels
// and are scaled into video pixels using --screen-width/--screen-height
// (obtain those from windows/window-info.ps1). Without screen dimensions the
// coordinates are interpreted as video pixels.
// Usage: node scripts/tests/skydive/sample-video.mjs --rect "dialog:100,100,640,360" --screen-width 2560 --screen-height 1600 [--cdp URL] [--out file.json]

import fs from 'node:fs';
import path from 'node:path';
import { CdpClient, DEFAULT_CDP_URL, sampleVideoRects } from './lib/cdp.mjs';
import { parseArgs, asList } from './lib/args.mjs';

const args = parseArgs();
const baseUrl = args.cdp || DEFAULT_CDP_URL;
const rawRects = asList(args.rect);
const rects = [];
for (const raw of rawRects) {
  const text = String(raw);
  const colon = text.indexOf(':');
  const label = colon > 0 ? text.slice(0, colon) : `rect${rects.length}`;
  const body = colon > 0 ? text.slice(colon + 1) : text;
  const parts = body.split(',').map((part) => Number(part.trim()));
  if (parts.length !== 4 || parts.some((value) => !Number.isFinite(value))) {
    console.error(`Invalid --rect "${text}"; expected label:x,y,w,h`);
    process.exit(2);
  }
  rects.push({ label, x: parts[0], y: parts[1], w: parts[2], h: parts[3] });
}

const client = await CdpClient.connect({ baseUrl });
try {
  const screenWidth = args.screenWidth !== undefined ? Number(args.screenWidth) : undefined;
  const screenHeight = args.screenHeight !== undefined ? Number(args.screenHeight) : undefined;
  const result = await sampleVideoRects(client, rects, { screenWidth, screenHeight });
  if (result.error) {
    console.log(JSON.stringify(result, null, 2));
    process.exitCode = 1;
  } else if (args.out) {
    const outPath = path.resolve(String(args.out));
    fs.mkdirSync(path.dirname(outPath), { recursive: true });
    fs.writeFileSync(outPath, JSON.stringify(result, null, 2));
    console.log(JSON.stringify({ ...result, savedTo: outPath }, null, 2));
  } else {
    console.log(JSON.stringify(result, null, 2));
  }
} catch (error) {
  console.error(error && error.message ? error.message : String(error));
  process.exitCode = 1;
} finally {
  client.close();
}
