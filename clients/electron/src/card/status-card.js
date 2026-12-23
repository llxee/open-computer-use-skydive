import { validateStatusSnapshot } from './status-model.mjs';

const RUNTIME_LABELS = Object.freeze({
  stopped: '已停止',
  listening: '监听中',
  attached: '已附加',
  streaming: '媒体流中',
  capturing: '采集中',
  paused: '已暂停',
  ended: '已结束',
  error: '错误',
});

const AGENT_LABELS = Object.freeze({
  unconfigured: '未配置',
  unavailable: '不可用',
  idle: '空闲',
  thinking: '思考中',
  requesting_images: '获取画面',
  acting: '执行动作',
  awaiting_consent: '等待确认',
  paused: '已暂停',
  error: '错误',
  done: '完成',
});

const CONNECTION_LABELS = Object.freeze({
  connected: '已连接',
  connecting: '连接中',
  unavailable: '不可用',
  disconnected: '已断开',
  error: '连接错误',
});

const MEDIA_LABELS = Object.freeze({
  unavailable: '不可用',
  stopped: '已停止',
  starting: '启动中',
  streaming: '流中',
  degraded: '降级',
  paused: '暂停',
  ended: '结束',
  error: '错误',
});

const TURN_LABELS = Object.freeze({
  idle: '空闲',
  running: '进行中',
  awaiting_consent: '等待确认',
  paused: '已暂停',
  done: '完成',
  error: '错误',
});

const PREEMPTION_LABELS = Object.freeze({
  none: '无新输入',
  interrupted: '新输入已抢占',
  queued: '新输入排队',
});

const EXCLUSION_LABELS = Object.freeze({
  unavailable: '不可用',
  pending: '待定',
  ready: '就绪',
  failed: '失败',
});

const elements = {
  card: document.querySelector('#status-card'),
  connection: document.querySelector('#card-connection'),
  runtimeStatus: document.querySelector('#runtime-status'),
  runtimeSession: document.querySelector('#runtime-session'),
  runtimeMedia: document.querySelector('#runtime-media'),
  runtimeCost: document.querySelector('#runtime-cost'),
  runtimeBuffer: document.querySelector('#runtime-buffer'),
  runtimeError: document.querySelector('#runtime-error'),
  exclusionStatus: document.querySelector('#exclusion-status'),
  agentStatus: document.querySelector('#agent-status'),
  agentModel: document.querySelector('#agent-model'),
  agentTurn: document.querySelector('#agent-turn'),
  agentUsage: document.querySelector('#agent-usage'),
  updated: document.querySelector('#card-updated'),
};

function setText(element, text) {
  if (element) {
    element.textContent = text;
  }
}

function displayValue(value, fallback = '—') {
  return value === null || value === undefined || value === '' ? fallback : String(value);
}

function labelFor(labels, value, fallback = '—') {
  if (typeof value !== 'string') {
    return fallback;
  }
  return Object.prototype.hasOwnProperty.call(labels, value) ? labels[value] : fallback;
}

function formatCost(requested, actual) {
  const reqScale = displayValue(requested.scalePercent);
  const actScale = displayValue(actual.scalePercent);
  const reqFps = displayValue(requested.maxFps);
  const actFps = displayValue(actual.maxFps);
  const fps = displayValue(actual.fps);
  return `scale ${reqScale}%→${actScale}% · fps ${reqFps}→${actFps} (${fps})`;
}

function formatBuffer(buffer) {
  const hasAny = ['count', 'maxImages', 'bytes', 'maxBytes'].some(
    (key) => buffer[key] !== null,
  );
  if (!hasAny) {
    return '—';
  }
  return `${displayValue(buffer.count)}/${displayValue(buffer.maxImages)} 张 · ${displayValue(buffer.bytes)}/${displayValue(buffer.maxBytes)} B`;
}

function formatTurn(turn) {
  const mode = turn.preemptionMode === 'queue' ? '排队' : '抢占';
  const event = labelFor(PREEMPTION_LABELS, turn.lastPreemption);
  return `${labelFor(TURN_LABELS, turn.status)} · ${mode}: ${event} · 待处理 ${turn.pendingUserInputs}`;
}

function formatUsage(usage) {
  const base = `turns=${usage.turns} calls=${usage.modelCalls} images=${usage.imagesRequested} actions=${usage.actions}`;
  if (usage.inputTokens > 0 || usage.outputTokens > 0) {
    return `${base} tokens=${usage.inputTokens}/${usage.outputTokens}`;
  }
  return base;
}

function renderSnapshot(snapshot) {
  if (elements.card) {
    const healthy =
      snapshot.connection.state === 'connected' &&
      snapshot.runtime.status !== 'error' &&
      snapshot.agent.status !== 'error';
    elements.card.dataset.status = healthy ? 'available' : 'pending';
  }
  setText(
    elements.connection,
    labelFor(CONNECTION_LABELS, snapshot.connection.state, '不可用'),
  );
  setText(elements.runtimeStatus, labelFor(RUNTIME_LABELS, snapshot.runtime.status));
  setText(
    elements.runtimeSession,
    `${displayValue(snapshot.runtime.sessionPhase)} / ${displayValue(snapshot.runtime.execution)}`,
  );
  const mediaLabel =
    snapshot.runtime.media === null
      ? '—'
      : labelFor(MEDIA_LABELS, snapshot.runtime.media, snapshot.runtime.media);
  setText(
    elements.runtimeMedia,
    `${mediaLabel} / ${displayValue(snapshot.runtime.encoder)}`,
  );
  setText(
    elements.runtimeCost,
    formatCost(snapshot.runtime.requested, snapshot.runtime.actual),
  );
  setText(elements.runtimeBuffer, formatBuffer(snapshot.runtime.imageBuffer));
  setText(elements.runtimeError, displayValue(snapshot.runtime.lastErrorCode));
  setText(
    elements.exclusionStatus,
    labelFor(EXCLUSION_LABELS, snapshot.exclusion.status, '不可用'),
  );
  setText(elements.agentStatus, labelFor(AGENT_LABELS, snapshot.agent.status));
  setText(elements.agentModel, displayValue(snapshot.agent.modelDisplayName, '未配置'));
  setText(elements.agentTurn, formatTurn(snapshot.agent.turn));
  setText(elements.agentUsage, formatUsage(snapshot.agent.usage));
  setText(elements.updated, `更新于 ${snapshot.generatedAt}`);
}

function renderUnavailable() {
  if (elements.card) {
    elements.card.dataset.status = 'unavailable';
  }
  setText(elements.connection, '不可用');
  setText(elements.runtimeStatus, '不可用');
  setText(elements.runtimeSession, '—');
  setText(elements.runtimeMedia, '—');
  setText(elements.runtimeCost, '—');
  setText(elements.runtimeBuffer, '—');
  setText(elements.runtimeError, '—');
  setText(elements.exclusionStatus, '不可用');
  setText(elements.agentStatus, '不可用');
  setText(elements.agentModel, '—');
  setText(elements.agentTurn, '—');
  setText(elements.agentUsage, '—');
  setText(elements.updated, '状态不可用：未收到有效快照或连接已断开');
}

function acceptSnapshot(payload) {
  const snapshot = validateStatusSnapshot(payload);
  if (!snapshot) {
    renderUnavailable();
    return;
  }
  renderSnapshot(snapshot);
}

const bridge = globalThis.skydiveStatusCard;

async function refreshSnapshot() {
  if (!bridge || typeof bridge.getSnapshot !== 'function') {
    renderUnavailable();
    return;
  }
  try {
    acceptSnapshot(await bridge.getSnapshot());
  } catch {
    renderUnavailable();
  }
}

document.documentElement.dataset.surface = 'status-card';
renderUnavailable();

if (bridge && typeof bridge.onSnapshot === 'function') {
  try {
    bridge.onSnapshot((payload) => {
      acceptSnapshot(payload);
    });
  } catch {
    // Subscription is best-effort; polling below still refreshes status.
  }
}

void refreshSnapshot();
setInterval(() => {
  void refreshSnapshot();
}, 1000);
