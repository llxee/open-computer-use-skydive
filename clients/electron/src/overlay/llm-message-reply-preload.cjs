'use strict';

const { contextBridge, ipcRenderer } = require('electron');

const LLM_MESSAGE_REPLY_CHANNEL = 'skydive:llm-message:reply';

// Explicit reply panel bridge: only fixed quick replies and bounded text over a
// narrow IPC channel. No Node APIs and no consent/decision IPC.
contextBridge.exposeInMainWorld(
  'skydiveLlmMessageReply',
  Object.freeze({
    sendReply(reply) {
      return ipcRenderer.invoke(LLM_MESSAGE_REPLY_CHANNEL, reply);
    },
  }),
);
