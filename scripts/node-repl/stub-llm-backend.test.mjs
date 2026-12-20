import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { createStubLlmBackend } from '../tests/skydive/lib/stub-llm-backend.mjs';

function parseSse(text) {
  return text
    .split('\n')
    .filter((line) => line.startsWith('data: '))
    .map((line) => line.slice(6))
    .filter((data) => data !== '[DONE]')
    .map((data) => JSON.parse(data));
}

function toolCallFromSse(text) {
  const events = parseSse(text);
  const call = events
    .flatMap((event) => (event.choices || []).flatMap((choice) => choice.delta?.tool_calls || []))
    .at(0);
  assert.ok(call, 'expected a tool call delta');
  return { id: call.id, name: call.function.name, arguments: JSON.parse(call.function.arguments) };
}

async function postChat(stub, body, headers = {}) {
  const response = await fetch(`${stub.url}/v1/chat/completions`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...headers },
    body: JSON.stringify(body),
  });
  assert.equal(response.status, 200);
  return response.text();
}

test('stub LLM backend returns fixed scripted tool calls and finish', async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ocu-stub-llm-'));
  const recordFile = path.join(dir, 'requests.json');
  const stub = await createStubLlmBackend({
    recordFile,
    script: [
      {
        tool: 'perform_actions',
        arguments: {
          version: 2,
          actions: [
            { type: 'click', target: { kind: 'element', snapshotId: 's1', elementIndex: 1 } },
            { type: 'type_text', target: { kind: 'element', snapshotId: 's1', elementIndex: 1 }, text: 'hello' },
          ],
        },
      },
      { finalAnswer: 'BATCH_DONE' },
    ],
  });
  try {
    const firstText = await postChat(
      stub,
      {
        model: 'stub-model',
        stream: true,
        messages: [
          { role: 'system', content: 'system' },
          { role: 'user', content: [{ type: 'text', text: 'User task: demo' }, { type: 'image_url', image_url: { url: 'data:image/jpeg;base64,AAAA' } }] },
        ],
      },
      { Authorization: 'Bearer secret-token-value' },
    );
    const first = toolCallFromSse(firstText);
    assert.equal(first.name, 'perform_actions');
    assert.equal(first.arguments.actions.length, 2);

    const second = toolCallFromSse(
      await postChat(stub, { model: 'stub-model', stream: true, messages: [{ role: 'user', content: 'continue' }] }),
    );
    assert.equal(second.name, 'finish');
    assert.deepEqual(second.arguments, { finalAnswer: 'BATCH_DONE' });

    const third = toolCallFromSse(
      await postChat(stub, { model: 'stub-model', stream: true, messages: [{ role: 'user', content: 'extra' }] }),
    );
    assert.equal(third.name, 'finish');
    assert.deepEqual(third.arguments, { finalAnswer: 'STUB_DONE' });

    const summary = stub.summary();
    assert.equal(summary.requestCount, 3);
    assert.equal(summary.serverErrors.length, 0);
    const recorded = JSON.parse(fs.readFileSync(recordFile, 'utf8'));
    assert.equal(recorded.requests.length, 3);
    assert.equal(recorded.requests[0].authorizationScheme, 'Bearer');
    assert.ok(!JSON.stringify(recorded).includes('secret-token-value'));
    assert.ok(!JSON.stringify(recorded).includes('data:image/jpeg;base64,AAAA'));
    assert.equal(recorded.requests[0].userText.includes('User task: demo'), true);
  } finally {
    await stub.close();
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('stub LLM backend supports a responder function inspecting request history', async () => {
  const seen = [];
  const stub = await createStubLlmBackend({
    script: (request) => {
      seen.push(request);
      if (seen.length === 1) {
        return { tool: 'finish', arguments: { finalAnswer: 'FIRST' } };
      }
      return `SEEN_${request.messages.length}`;
    },
  });
  try {
    assert.deepEqual(toolCallFromSse(await postChat(stub, { messages: [{ role: 'user', content: 'one' }] })).arguments, {
      finalAnswer: 'FIRST',
    });
    assert.deepEqual(toolCallFromSse(await postChat(stub, { messages: [{ role: 'user', content: 'a' }, { role: 'user', content: 'b' }] })).arguments, {
      finalAnswer: 'SEEN_2',
    });
    assert.equal(seen.length, 2);
    assert.equal(seen[0].index, 1);
  } finally {
    await stub.close();
  }
});
