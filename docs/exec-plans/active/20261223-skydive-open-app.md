# 日常任务：打开尚未运行的程序

用户连续两次任务失败：模型反复尝试唤出自动隐藏任务栏，或在键盘参数/焦点校验上失败。检查日志同时发现，启动器实际使用的仓库根 `dist` 仍停留在旧构建，上一轮修复被误输出到了 `apps/OpenComputerUseWindows/dist`。

1. 将 Native 提示词改为短而明确的打开程序流程：`win+r` → 检查新截图中的 Windows Run → 分步输入程序名/回车 → 验证目标窗口；未知程序名时在 Run 中输入 `shell:AppsFolder` 后按可见图标/名称选择。删除每轮上下文强制“先悬停底边”的指令，避免循环空转。
2. 运行时只对单 Win 修饰键组合允许 `Win` 按下后的预期焦点切换；普通组合键仍在按键之间校验焦点。裸 `win`、缺少的 `params.key`/`params.text` 及其他格式错误返回可纠正的 `action/invalid_target`，不再伪装为焦点变化。
3. Provider 在发往运行时前校验 Native 参数，并返回简短纠错提示，不泄露输入文本；Schema 要求 `params` 并说明 `win+r`、允许键名和 `move` 参数约束。继续保留停止浮窗保护、点击默认 0ms 等待和 observe 禁用。
4. 最后从仓库根 `dist` 重建并被启动器实际使用；验证 PS 焦点/组合键测试、Provider schema/参数与提示词测试、全量 Go/Node 回归，不关闭用户进程。真实 Windows Run 启动留待用户重启应用后复测；运行中的旧 runtime 需关闭 Electron 后重新启动才会加载新二进制。

验收：`win+r` 在模拟焦点切换下按 `Win down → R down → R up → Win up` 释放，普通 `ctrl+t` 中途焦点漂移仍被拒绝；提示词与参数校验在测试中覆盖打开未运行程序流程及纠正错误。
