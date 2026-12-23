# 日常任务：误触停止与无结果退出

现场：末次点击只有开始事件，坐标落在同进程停止浮窗现测范围，随后任务无结果关闭。不能推断已送达、未发送或由谁停止。

1. 原生派发按实际命中窗口拒绝对停止浮窗的自动输入，保留人工停止、权限与目标检查；不透传、不重放。
2. 区分浮窗停止、主面板停止和异常中断，让无结果退出有明确提示。普通点击避免默认长等待；给模型明确的受阻反馈和收尾要求。
3. 以隔离命中测试、控制器/显示回归、模型参数测试验证；不对正在使用的桌面发输入，不关闭用户进程。回退按层撤销并同步重建。

结果：虚拟桌面 fixture 在模拟停止浮窗命中时确认预检返回 `safety/protected_target`，普通和无标题 Electron 窗口通过；实际 mouse-action fixture 亦确认命中 stop pill 时派发返回 `safety/protected_target`。无结果退出加来源标记及 UI 提示，Native `model_step` 对被拒工具调用只记固定分类 `invalid_tool_call`/`target_validation`。日志中的普通点击默认等待从 5s 降为 0ms。Node 167/167、全量 Windows Go 包与 host 测试、`go vet ./...` 通过。runtime 与 host 已重建到仓库 dist；用户 Electron 仍在运行，因此新 UI 需 Electron 下次正常重启后加载，未关闭任何用户进程。实时命中检查在实际 button-down 前重复运行，以封闭预检后出现遮挡层的竞态。
