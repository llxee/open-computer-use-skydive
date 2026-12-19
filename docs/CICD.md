# CI/CD 说明

这个模板自带一套不依赖具体语言栈的 CI/CD 骨架。

## 基础门禁

`.github/workflows/ci.yml` 在每个 PR、main push 和手动触发时，用 ubuntu-24.04（Node 24、Go 版本由根目录的 `.go-version` 指定，与发布和 Windows 观察 workflow 共用）运行 `scripts/ci.sh`：文档骨架、仓库卫生、Action SHA 固定、脚本语法、Node / Python 单测，以及 Linux / Windows runtime 的 `go test`。只需 `contents: read`，不发布制品。`scripts/check-repo-hygiene.sh` 只要求仓库里真实存在、真被用到的文件。

## 当前 release 入口

- `scripts/release-package.sh`：构建 universal `Open Computer Use.app`，cross-compile Linux / Windows runtime，stage 三个既有 root/alias npm 包；每个包都会内置 macOS app、Linux binaries 和 Windows exes，并暴露 `open-computer-use` / `ocu` 等 npm bin 入口。脚本同时调用 `scripts/package-github-release-assets.sh`，产出 npm tarballs、GitHub Release 直接下载制品与对应 manifest。正式 release 必须使用 Apple 签名身份并内嵌四个同团队、同架构的 Locked Use 组件；本地 debug/dev 构建可显式关闭 Locked Use 嵌入以使用 ad-hoc signing。
- `scripts/package-github-release-assets.sh`：把已构建的 universal `.app`、Linux 双架构 binary、Windows 双架构 `.exe` 和 `open-computer-use` skill 封装到 `dist/release/github/`，并生成 `SHA256SUMS` 与 `release-assets-manifest.json`。macOS 必须分发完整 app bundle，不能把 bundle 内 binary 当成独立安装包。
- `scripts/build-cursor-motion-dmg.sh`：本地构建 `Cursor Motion.app` 并封装 `dist/release/cursor-motion/CursorMotion-<version>.dmg`，支持 `native` / `arm64` / `x86_64` / `universal`。
- `scripts/build-open-computer-use-linux.sh`：本地构建实验性 Linux `open-computer-use` binary，支持 `arm64` / `amd64`；release package 会把这两个产物内置进既有 npm 包的 `dist/linux/`。
- `scripts/build-open-computer-use-windows.sh`：本地构建实验性 Windows `open-computer-use.exe`，支持 `arm64` / `amd64`；release package 会把这两个产物内置进既有 npm 包的 `dist/windows/`。
- `.github/workflows/release.yml`：支持 push semver tag 自动发布，也支持手动触发；tag push 时会并行构建 npm/direct-download artifacts 与 `Cursor Motion` DMG，只有两个构建 job 都成功后，单一汇总 job 才会创建或更新 GitHub Release 并上传全套 assets。`Open Computer Use` 的 npm 与 app 正式制品需要 `OPEN_COMPUTER_USE_CODESIGN_*` secrets；workflow 导入 `Developer ID Application` 证书，以同一 identity 对主 App 与四个 Locked Use 组件签名并检查，缺少身份时构建失败。tag 发布和手动选择发布 npm 都必须配置完整的 `APPLE_NOTARY_*` 与 `APPLE_DEVELOPER_TEAM_ID` secrets，缺失即失败；手动只构建仍可跳过公证。先通过 `scripts/notarize-open-computer-use.sh` 公证 Locked Use 安装组件、为授权 bundle 和 Guardian 附票据，再重签、公证并 staple 主 App。最后用 `scripts/release-package.sh --skip-build` 刷新 npm staging、tarballs 和直接下载制品，避免分发公证前的副本；`Cursor Motion` DMG 同样必须具有签名 / 公证凭据，公证状态必须为 `Accepted`，并通过 staple 和票据 validate。

公证流程的离线编排回归：`python3 scripts/tests/locked-use-notarization.test.py`。票据经真实 staging、三个 npm 包与直接下载 ZIP 打包的回归：`python3 scripts/tests/locked-use-release-packaging.test.py`。发布门槛回归：`python3 scripts/tests/locked-use-release-policy.test.py`，执行 workflow 实际 shell，覆盖缺少凭据、失败阻断与重打包顺序，并检查手动 npm 发布与公证使用同一触发条件。这三项已接入 `scripts/ci.sh`，也由 `.github/workflows/locked-use-distribution.yml` 在相关 PR 和 main 变更上独立运行。

workflow 显示名为 `locked-use-distribution-tests`，只是测试入口，不新增发行包或发布渠道；触发范围包含 npm staging、直接下载打包脚本及其输入。

测试使用微型预构建文件，运行仓库真实 staging / 归档脚本，仅替代 macOS 的 `codesign`、`lipo` 和 `ditto`，检查三个包中的主 App / 授权插件 / Guardian 票据字节、旧 staging 清理及制品 manifest；缺失预构建 runtime 时必须停止。不会向 Apple 提交软件或修改本机认证配置。签名、资源封印和真实认证加载仍须另外验证，见 [Locked Use 冷加载诊断](references/macos-locked-use-cold-auth-latency.md)。

`OPEN_COMPUTER_USE_APP_VARIANT=dev` 仅供直接构建优化后的开发身份 App。release / npm 打包和插件安装会在构建、清理或复制前拒绝此变量，需先 unset；避免 Dev 构建保留了旧正式包后误分发旧包。隔离回归：`node --test scripts/tests/app-variant.test.mjs`，已接入分发 workflow。

## 设计原则

这套默认流水线的目标，是在项目真正成形前先把交付链路搭起来，而不是假装已经知道未来项目该怎么 build 和 deploy。

当新项目的技术栈确定后，你应该继续在 `scripts/release-package.sh` 这条真实构建链路上扩展，而不是另起一套平行流程。

所有 GitHub Actions 都已经 pin 到 commit SHA。后续升级 action 时，也要继续保持这个约束。

## Windows 观察与输入回归

`.github/workflows/windows-observation.yml` 在相关 PR 上运行 Windows Go 测试、PowerShell 生产采集函数测试，以及独立 WPF / native MCP smoke，也支持手动触发。工作流仅需 `contents: read`，沿用固定 SHA 的 checkout / setup-node / setup-go，不发布制品。桌面 smoke 使用自己的窗口，验证采集开关、索引与 UIA 设值，以及正常 / 1x1 / 最小化 / cloaked 窗口的截图边界。输入回归另外验证默认窗口消息滚动、四向物理滚轮、点击 / 拖拽 / 组合键和 stale / 遮挡拒绝，并运行 PowerShell 故障注入测试检查释放保护。复现命令见 [按需观察](selective-observation.md)与 [Windows 输入](windows-input.md)。

## 推荐接入顺序

1. 保留 `ci.yml`，作为仓库的基础门禁。
2. 在 `scripts/ci.sh` 里继续叠加项目自己的验证命令。
3. 在 `scripts/release-package.sh` 已有的真实构建基础上继续扩展 release 产物。
4. 技术栈和环境稳定后，再补具体的部署 job。
5. 即使交付方式变化，SBOM 和 provenance 这类供应链能力也建议保留。

## 默认 release 产物

当前 release 流水线会产出：

- `dist/release/release-manifest.json`
- `dist/release/npm/open-computer-use-<version>.tgz`
- `dist/release/npm/open-computer-use-mcp-<version>.tgz`
- `dist/release/npm/open-codex-computer-use-mcp-<version>.tgz`
- `dist/release/github/Open-Computer-Use-<version>-macOS-universal.app.zip`
- `dist/release/github/open-computer-use-cli-<version>-linux-{arm64,amd64}.tar.gz`
- `dist/release/github/open-computer-use-cli-<version>-windows-{arm64,amd64}.zip`
- `dist/release/github/open-computer-use-skill.zip`
- `dist/release/github/open-computer-use.skill`
- `dist/release/github/SHA256SUMS`
- `dist/release/github/release-assets-manifest.json`
- `dist/release/cursor-motion/CursorMotion-<version>.dmg`
- GitHub Actions 中上传的 npm 与 direct-download release artifacts
- GitHub Releases 中上述 direct-download assets 与和 tag 对齐的 `CursorMotion-<version>.dmg`

也就是说，即使项目还没进入更复杂的部署阶段，仓库现在也同时具备 npm 分发链路，以及由 git tag 驱动、覆盖 macOS / Linux / Windows 和 skill 的直接下载链路。

## Skydive 实时运行时（MVP 已收尾：真实 Electron E2E/S2 像素排除/QPC 短场景验证通过，S1 回环设计豁免，交互式 E2E 未接入 CI）
Skydive MVP 代码已实现 runtime/协议状态机、原生 helper、Electron 隔离宿主与单元测试；`.github/workflows/windows-observation.yml` 已扩展 `paths`（`apps/OpenComputerUseNativeWindows/**`、helper 构建脚本）并执行 `go test`/`go vet`、Go 构建与原生 helper 构建/`--version` 校验；本地/CI 回归包含 Go/Node 共享向量（`scripts/node-repl/realtime-protocol.test.mjs`）、legacy MCP golden 子集（`legacy_mcp_golden_test.go`）与已修复的 Windows Node 基线（55/55）。2026-12-19 手工真实 Electron 45.7.0 E2E 已验证真解码 `<video>`、采集授权原生框 allow/deny、受保护目标确认 allow、原生确认对话框经暂停/恢复采集排除、指示窗像素排除、grant-reuse、慢 UIA 与 5 分钟耐久（`scripts/tests/skydive` 的 e2e/grant-reuse/slow-uia 场景，e2e-s2fix4/grant-reuse-final/slow-uia-final/e2e-5min 全通过；5min 16985 帧/56.62fps/maxGap 91.7ms，动作 ok/delivered，清理干净）；QPC 延迟短场景 `e2e-metrics-smoke2` exit 0（5 分钟 QPC 联合重跑按用户决定跳过）；性能基线 JSON 位于 `design-docs/skydive-realtime/baselines/2026-12-19-mvp-windows.json`；S1 抓包已按用户决定豁免（RTC 回环设计）。2026-12-20 按用户决定收尾并等待真实模型测试。**真实桌面媒体 CI、Electron 真解码 E2E 与交互式性能基线仍未接入 CI**。范围与验收见 [12-mvp.md](design-docs/skydive-realtime/12-mvp.md) 和 [10-delivery-testing-roadmap.md](design-docs/skydive-realtime/10-delivery-testing-roadmap.md)，实施步骤见执行计划 [20261215-skydive-realtime-mvp.md](exec-plans/active/20261215-skydive-realtime-mvp.md) 与证据 [20261219-2355-skydive-s2-dialog-indicator-fix.md](histories/2026-12/20261219-2355-skydive-s2-dialog-indicator-fix.md)、[20261220-0030-skydive-5min-endurance-and-baseline.md](histories/2026-12/20261220-0030-skydive-5min-endurance-and-baseline.md)、[20261220-0045-skydive-qpc-metrics.md](histories/2026-12/20261220-0045-skydive-qpc-metrics.md)。
- **workflow 现状**：保留现有 `go test` / `go build`、PowerShell 单测与 WPF smoke 作为兼容回归门禁；新增 native helper 构建与版本检查步骤，不改现有 smoke 门禁的语义。
- **交互式 Windows 任务**：未来新增需要交互式桌面与 GPU 的任务，运行真实 WGC/Media Foundation 采集编码、Electron 真解码 E2E 与无媒体落盘/无外部流量检查；记录基线 JSON 指标 artifact。适用于无头 runner 的步骤需明确平台范围与跳过策略。
- **工具链依赖**：按 `.go-version` 安装 Go 1.26.1、Node（参考宿主依赖独立安装/缓存，不进 npm 主包），以及 VS/MSVC/CMake/Windows SDK 构建原生 helper；`scripts/build-open-computer-use-windows.sh` 在 Windows 上需要 `pwsh` 7 调用 helper 构建脚本。
