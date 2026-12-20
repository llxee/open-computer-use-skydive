// Scriptable local OpenAI-compatible Chat Completions stub for fast,
// deterministic Skydive functional tests. It returns fixed assistant responses
// (tool calls or finish) in the exact SSE wire format used by the Go
// agentopenai provider, so host/runtime/Electron tests can run without a real
// model or credential.
//
// Usage:
//   const stub = await createStubLlmBackend({
//     recordFile: path.join(outDir, 'stub-requests.json'),
//     script: [
//       { tool: 'perform_actions', arguments: { version: 2, actions: [...] } },
//       { tool: 'finish', arguments: { finalAnswer: 'STUB_DONE' } },
//     ],
//   });
//   // start skydive-agent-host with --api-endpoint `${stub.url}/v1`
//   // and OCU_MODEL_API_KEY=unused-stub-key
//
// A step may also be a function `(request, index) => step` (sync or async) for
// tests that inspect the request history (for example to assert that a batch
// result reached the model). Unscripted requests get a fixed finish answer so
// a mis-scripted test terminates instead of hanging.
//
// Evidence is redacted: only the Authorization scheme is recorded, never its
// value; image data URLs are replaced by a marker; long text is truncated.

import http from 'node:http';
import fs from 'node:fs';

const CLOSE_TIMEOUT_MS = 3000;
const MAX_RECORDED_TEXT = 2048;

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function textParts(content) {
  if (typeof content === 'string') return [content];
  if (!Array.isArray(content)) return [];
  return content
    .filter(
      (part) =>
        part &&
        typeof part.text === 'string' &&
        (part.type === 'text' || part.type === 'output_text'),
    )
    .map((part) => part.text);
}

function extractUserText(messages) {
  const lines = [];
  for (const message of messages || []) {
    if (!message || message.role === 'system') continue;
    for (const text of textParts(message.content)) {
      lines.push(text);
    }
  }
  return lines.join('\n');
}

function sanitizeMessages(messages) {
  return (messages || []).map((message) => {
    if (!message) return message;
    if (Array.isArray(message.content)) {
      return {
        role: message.role,
        content: message.content.map((part) => {
          if (part && part.type === 'image_url') {
            return { type: 'image_url', image_url: { url: '<omitted image data>' } };
          }
          if (part && typeof part.text === 'string' && part.text.length > MAX_RECORDED_TEXT) {
            return { ...part, text: `${part.text.slice(0, MAX_RECORDED_TEXT)}…<truncated>` };
          }
          return part;
        }),
      };
    }
    return {
      role: message.role,
      content:
        typeof message.content === 'string' && message.content.length > MAX_RECORDED_TEXT
          ? `${message.content.slice(0, MAX_RECORDED_TEXT)}…<truncated>`
          : message.content,
    };
  });
}

function normalizeStep(step, defaultFinalAnswer) {
  if (step === undefined || step === null) {
    return { kind: 'finish', name: 'finish', arguments: { finalAnswer: defaultFinalAnswer } };
  }
  if (typeof step === 'string') {
    return { kind: 'finish', name: 'finish', arguments: { finalAnswer: step } };
  }
  if (typeof step.finalAnswer === 'string' && !step.tool && !step.toolName) {
    return { kind: 'finish', name: 'finish', arguments: { finalAnswer: step.finalAnswer } };
  }
  const name = step.tool || step.toolName || step.name || 'finish';
  if (name === 'finish' && step.arguments === undefined && typeof step.finalAnswer !== 'string') {
    return { kind: 'finish', name, arguments: { finalAnswer: defaultFinalAnswer } };
  }
  return {
    kind: name === 'finish' ? 'finish' : 'tool',
    name,
    arguments: step.arguments && typeof step.arguments === 'object' ? step.arguments : {},
  };
}

export async function createStubLlmBackend({
  script = [],
  recordFile = '',
  defaultFinalAnswer = 'STUB_DONE',
  model = '',
} = {}) {
  const steps = Array.isArray(script) ? [...script] : script;
  const isScriptedArray = Array.isArray(steps);
  const requests = [];
  const serverErrors = [];
  const sockets = new Set();
  let closed = false;

  const persist = () => {
    if (!recordFile) return;
    fs.writeFileSync(
      recordFile,
      JSON.stringify(
        {
          scripted: isScriptedArray ? steps.length : 'function',
          defaultFinalAnswer,
          requests,
          serverErrors,
        },
        null,
        2,
      ),
    );
  };

  async function readBody(req) {
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    return Buffer.concat(chunks).toString('utf8');
  }

  function sse(res, payload) {
    res.write(`data: ${JSON.stringify(payload)}\n\n`);
  }

  function respondToolCall(res, name, args, callId) {
    res.writeHead(200, {
      'Content-Type': 'text/event-stream',
      'Cache-Control': 'no-cache',
      Connection: 'keep-alive',
    });
    sse(res, {
      choices: [
        {
          index: 0,
          delta: {
            role: 'assistant',
            tool_calls: [
              {
                index: 0,
                id: callId,
                type: 'function',
                function: { name, arguments: JSON.stringify(args ?? {}) },
              },
            ],
          },
          finish_reason: null,
        },
      ],
    });
    sse(res, {
      choices: [{ index: 0, delta: {}, finish_reason: 'tool_calls' }],
      usage: { prompt_tokens: 21, completion_tokens: 11, total_tokens: 32 },
    });
    res.write('data: [DONE]\n\n');
    res.end();
  }

  async function chooseStep(request, index) {
    if (!isScriptedArray) {
      if (typeof steps === 'function') {
        const chosen = await steps(request, index);
        return { step: normalizeStep(chosen, defaultFinalAnswer), source: 'function' };
      }
      if (steps && typeof steps.then === 'function') {
        const resolved = await steps;
        const chosen = Array.isArray(resolved) ? resolved[index] : undefined;
        return { step: normalizeStep(chosen, defaultFinalAnswer), source: chosen === undefined ? 'default' : 'script' };
      }
      return { step: normalizeStep(undefined, defaultFinalAnswer), source: 'default' };
    }
    if (index < steps.length) {
      return { step: normalizeStep(steps[index], defaultFinalAnswer), source: 'script' };
    }
    return { step: normalizeStep(undefined, defaultFinalAnswer), source: 'default' };
  }

  async function handle(req, res) {
    res.on('error', () => {});
    let raw;
    try {
      raw = await readBody(req);
    } catch (error) {
      serverErrors.push(`read_body: ${String((error && error.message) || error).slice(0, 200)}`);
      try {
        res.destroy();
      } catch {
        // ignore
      }
      return;
    }
    const url = String(req.url || '');
    if (req.method !== 'POST' || !url.endsWith('/chat/completions')) {
      res.writeHead(404, { 'Content-Type': 'application/json' });
      res.end('{"error":{"message":"not found"}}');
      return;
    }
    let body = null;
    try {
      body = JSON.parse(raw);
    } catch {
      body = null;
    }
    const messages = (body && body.messages) || [];
    const fullUserText = extractUserText(messages);
    const index = requests.length;
    const record = {
      index: index + 1,
      receivedAt: new Date().toISOString(),
      path: url,
      model: body && body.model,
      stream: Boolean(body && body.stream === true),
      toolChoice: body && body.tool_choice,
      toolNames: ((body && body.tools) || [])
        .map((tool) => tool && tool.function && tool.function.name)
        .filter(Boolean),
      authorizationScheme: String(req.headers.authorization || '').split(' ')[0],
      messageCount: messages.length,
      userText: fullUserText.slice(0, MAX_RECORDED_TEXT),
      messages: sanitizeMessages(messages),
      responded: '',
      responseSource: '',
      tool: '',
      error: '',
    };
    requests.push(record);
    res.on('close', () => {
      if (!res.writableEnded) record.abortedBeforeResponse = true;
    });
    persist();

    try {
      // Script functions receive the untruncated user text so they can parse
      // the observation; only the recorded copy is truncated.
      const scriptView = { ...record, userText: fullUserText };
      const { step, source } = await chooseStep(scriptView, index);
      record.responseSource = source;
      record.tool = step.name;
      record.responded = step.kind === 'finish' ? 'finish' : 'tool';
      if (closed || res.destroyed || res.writableEnded) {
        record.abortedBeforeResponse = true;
        persist();
        return;
      }
      respondToolCall(res, step.name, step.arguments, `call_stub_${record.index}`);
      persist();
    } catch (error) {
      record.error = String((error && error.message) || error).slice(0, 200);
      try {
        res.destroy();
      } catch {
        // ignore
      }
      persist();
    }
  }

  const server = http.createServer((req, res) => {
    void handle(req, res).catch((error) => {
      serverErrors.push(String((error && error.message) || error).slice(0, 200));
      try {
        res.destroy();
      } catch {
        // ignore
      }
    });
  });
  server.on('connection', (socket) => {
    sockets.add(socket);
    socket.on('close', () => sockets.delete(socket));
  });
  server.on('clientError', (_error, socket) => {
    try {
      socket.destroy();
    } catch {
      // ignore
    }
  });

  await new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  const address = server.address();

  return {
    url: `http://127.0.0.1:${address.port}`,
    model,
    get requestCount() {
      return requests.length;
    },
    async waitForRequestCount(count, timeoutMs = 30000) {
      const started = Date.now();
      while (requests.length < count) {
        if (Date.now() - started > timeoutMs) {
          throw new Error(`stub backend timed out waiting for ${count} requests (got ${requests.length})`);
        }
        await sleep(50);
      }
      return requests[count - 1];
    },
    summary() {
      return {
        started: true,
        url: `http://127.0.0.1:${address.port}`,
        requestCount: requests.length,
        serverErrors,
        requests: requests.map((record) => ({
          index: record.index,
          model: record.model,
          stream: record.stream,
          toolNames: record.toolNames,
          tool: record.tool,
          responded: record.responded,
          responseSource: record.responseSource,
          abortedBeforeResponse: Boolean(record.abortedBeforeResponse),
          error: record.error,
        })),
      };
    },
    async close() {
      closed = true;
      for (const socket of sockets) {
        try {
          socket.destroy();
        } catch {
          // ignore
        }
      }
      await Promise.race([
        new Promise((resolve) => server.close(() => resolve())),
        sleep(CLOSE_TIMEOUT_MS),
      ]);
      persist();
    },
  };
}
