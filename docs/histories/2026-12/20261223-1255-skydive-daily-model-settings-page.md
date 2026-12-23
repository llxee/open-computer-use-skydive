# 新增设置页面：选择 Agent 使用的模型

## 用户要求

> 呃，往现在的版本里面加一个设置页面，可以自行选择agent的使用的模型。

## 改动

- `clients/electron/src/daily/daily-model.mjs`
  - 新增 `DEFAULT_DAILY_MODEL = 'deepseek-v4.1-flash'`、`DAILY_MODEL_OPTIONS`（33 个 OpenCode Go 模型选项，含默认模型）与 `validateDailyModelId`（非空、≤128 字符、仅允许 `[A-Za-z0-9][A-Za-z0-9._:/-]*`）。
- `clients/electron/src/main.js`
  - 新增持久化设置文件 `userData/daily-settings.json`（仅 `{version:1, model}`，不含密钥）；启动时加载。
  - 新增 IPC `skydive:daily:get-settings` / `skydive:daily:set-model`：返回模型列表、当前生效模型、保存模型与是否由环境变量覆盖；校验模型 ID；任务运行中返回 `daily/busy`；空闲时切换模型会通过 `stopDailyHostForUser()` 关闭旧 host，下一次任务用新模型启动新 host/session/media。
  - 模型优先级：设置页本次会话保存值 > 环境变量 `OCU_DAILY_MODEL` > 持久化设置 > `DEFAULT_DAILY_MODEL`；未在设置页保存前，启动参数/环境变量覆盖优先生效（保证 stub/real 测试与 CLI 覆盖行为）。
  - `getDailyController()` 使用 `buildDailyControllerEnv()` 注入有效 `OCU_DAILY_MODEL`。
- `clients/electron/src/preload.cjs`
  - 暴露窄方法 `getDailySettings()` 与 `setDailyModel(model)`（预加载侧校验字符串与长度，主进程再严格校验）。
- `clients/electron/src/renderer/index.html` / `renderer.js` / `styles.css`
  - 每日助手面板头部新增“设置”按钮；新增 `#daily-settings-panel` 设置页（打开时隐藏每日面板，关闭返回）。
  - 设置页包含 Agent 模型下拉（OpenCode Go 模型列表 + “自定义模型 ID…”）、自定义输入框、当前生效模型说明、保存按钮与状态提示；任务运行中保存按钮禁用并提示先停止任务；保存成功后提示下一次任务生效（会重新启动代理并请求采集授权）。
- 测试
  - `scripts/node-repl/daily-model.test.mjs`：新增 `validateDailyModelId` 单测、preload `getDailySettings`/`setDailyModel` 调用与校验测试、main 设置持久化/忙检查/空闲重启 host 源检查、renderer 设置页元素与事件检查。
- 文档：更新 `docs/design-docs/skydive-realtime/24-daily-use.md`（设置页面行为、IPC/preload、验证记录）。

## 验证

- Node：`node --check` main.js/preload.cjs/daily-model.mjs/renderer.js exit 0；`node --test scripts/node-repl/*.test.mjs` **157/157 通过**。
- stub 日常 E2E：`daily-settings-smoke-20261223-125211` `passed=true failedChecks=[]`（正常日常流程回归）。
- 设置页 UI smoke（隔离运行 Electron + CDP）：设置页可打开、模型下拉 34 项（33 模型 + 自定义）、默认选中 `deepseek-v4.1-flash`、当前生效模型文案显示、保存 `glm-5.4` 与自定义 `custom-model-x` 写入 `daily-settings.json`、自定义输入行显示、关闭返回每日面板；测试后已删除临时设置文件恢复用户配置。
- 仅改 Electron 源码/测试，无需重建 Go 二进制（`dist/windows/amd64/skydive-agent-host.exe` 仍为 12:46:40 的 8,203,264 字节版本）。

## 限制

- 模型列表为当前 OpenCode Go 常用模型静态快照；列表外模型可通过“自定义模型 ID”输入。Provider 固定为 `opencode-go`（与现有 host/凭据模型一致）。
- 文本模式切换模型会关闭空闲 host（停止媒体/会话），下一次任务重新请求采集授权；任务运行中不允许切换。实时模式仍只取消回复/后台任务，实时模型由 `OCU_DAILY_REALTIME_MODEL` 单独控制。
- 真实模型 E2E 未在切换模型后重新跑多模型推理（仅 UI 持久化与默认模型 E2E 已验证）。
