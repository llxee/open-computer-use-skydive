// Minimal fake OpenAI-compatible Chat Completions server for deterministic
// Skydive host E2Es. It answers the exact streaming wire format the Go
// agentopenai provider sends (SSE, stream:true, stream_options.include_usage)
// and scripts one overlay -> hold -> finish sequence followed by a reply turn:
//
//   request 1            -> show_overlay tool call (message only)
//   request 2            -> HOLD until release() (the test resolves it after
//                           the host accepted the overlay reply), then finish
//                           "TURN_ONE_DONE"; in interrupt mode the host cancels
//                           this request, so the socket is already gone
//   request N (input ==
//   replyText)           -> finish "QUEUED_REPLY_HANDLED"
//
// A request is classified by the "User task:" line the provider puts in its
// user message, not by arrival order, so a reply that races ahead of the held
// request cannot be mis-scripted.
//
// Recorded evidence never includes credentials: only the Authorization scheme
// is noted, never its value. Image data URLs are replaced with a marker so the
// request record stays readable.

import http from 'node:http';
import fs from 'node:fs';

const HOLD_SETTLE_MS = 500;
const CLOSE_TIMEOUT_MS = 3000;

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

function extractUserTask(messages) {
  for (const message of messages || []) {
    if (!message || message.role === 'system') continue;
    for (const text of textParts(message.content)) {
      const match = /(?:^|\n)User task: ([^\n]*)/.exec(text);
      if (match) return match[1].trim();
    }
  }
  return '';
}

function sanitizeMessages(messages) {
  return (messages || []).map((message) => {
    if (!message) return message;
    if (Array.isArray(message.content)) {
      return {
        role: message.role,
        content: message.content.map((part) =>
          part && part.type === 'image_url'
            ? { type: 'image_url', image_url: { url: '<omitted image data>' } }
            : part,
        ),
      };
    }
    return { role: message.role, content: message.content };
  });
}

export async function createFakeOpenAIProvider({ recordFile, replyText = 'QUEUE_ME' } = {}) {
  const requests = [];
  const serverErrors = [];
  const sockets = new Set();
  let releaseReason = '';
  let releaseResolve = null;
  const holdPromise = new Promise((resolve) => {
    releaseResolve = resolve;
  });

  const release = (reason = 'test') => {
    if (!releaseResolve) return false;
    releaseReason = reason;
    const resolve = releaseResolve;
    releaseResolve = null;
    resolve();
    return true;
  };

  const persist = () => {
    if (!recordFile) return;
    fs.writeFileSync(
      recordFile,
      JSON.stringify({ replyText, holdReleased: releaseReason, serverErrors, requests }, null, 2),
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
                function: { name, arguments: JSON.stringify(args) },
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
    const userTask = extractUserTask(messages);
    const record = {
      index: requests.length + 1,
      receivedAt: new Date().toISOString(),
      path: url,
      model: body && body.model,
      stream: Boolean(body && body.stream === true),
      streamOptions: (body && body.stream_options) || null,
      toolChoice: body && body.tool_choice,
      toolNames: ((body && body.tools) || [])
        .map((tool) => tool && tool.function && tool.function.name)
        .filter(Boolean),
      authorizationScheme: String(req.headers.authorization || '').split(' ')[0],
      messageCount: messages.length,
      userTask,
      messages: sanitizeMessages(messages),
      held: false,
      holdReleased: '',
      abortedBeforeResponse: false,
      responded: '',
      error: '',
    };
    requests.push(record);
    res.on('close', () => {
      if (!res.writableEnded) record.abortedBeforeResponse = true;
    });
    persist();

    try {
      if (userTask === replyText) {
        record.responded = 'reply-turn';
        respondToolCall(res, 'finish', { finalAnswer: 'QUEUED_REPLY_HANDLED' }, `call_reply_${record.index}`);
        persist();
        return;
      }
      const priorNonReply = requests.filter(
        (item) => item !== record && item.userTask !== replyText && !item.error,
      ).length;
      if (priorNonReply === 0) {
        record.responded = 'overlay';
        respondToolCall(
          res,
          'show_overlay',
          { message: { text: `Reply ${replyText} to continue`, severity: 'info', ttlMs: 60000 } },
          `call_overlay_${record.index}`,
        );
        persist();
        return;
      }
      if (priorNonReply === 1) {
        record.held = true;
        persist();
        await holdPromise;
        record.holdReleased = releaseReason || 'test';
        await sleep(HOLD_SETTLE_MS);
        if (res.destroyed || res.writableEnded) {
          record.abortedBeforeResponse = true;
          persist();
          return;
        }
        record.responded = 'held-finish';
        respondToolCall(res, 'finish', { finalAnswer: 'TURN_ONE_DONE' }, `call_finish_${record.index}`);
        persist();
        return;
      }
      record.responded = 'unexpected';
      respondToolCall(
        res,
        'finish',
        { finalAnswer: 'UNEXPECTED_EXTRA_PROVIDER_TURN' },
        `call_extra_${record.index}`,
      );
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
  server.on('clientError', (error, socket) => {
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
    release,
    summary() {
      const held = requests.find((item) => item.held) || null;
      const reply = requests.find((item) => item.userTask === replyText) || null;
      return {
        started: true,
        requestCount: requests.length,
        holdReleased: releaseReason,
        heldRequestIndex: held ? held.index : 0,
        heldRequestAborted: held ? held.abortedBeforeResponse : false,
        replyRequestIndex: reply ? reply.index : 0,
        replyRequestInput: reply ? reply.userTask : '',
        unexpectedRequests: requests.filter((item) => item.responded === 'unexpected' || item.error).length,
        serverErrors,
        requests: requests.map((item) => ({
          index: item.index,
          userTask: item.userTask,
          responded: item.responded,
          held: item.held,
          abortedBeforeResponse: item.abortedBeforeResponse,
        })),
      };
    },
    async close() {
      release('server_closed');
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
