---
name: agy-nexus
description: AGY Nexus 本地守护进程、账号池快照轮换与 HZ 远程隧道管理工具。用户要求打开 Nexus 控制台、录入/切换 AGY 账号或检查平板远程连接状态时使用。
---

# AGY Nexus 控制台

- 使用 `open_nexus` 打开侧边栏/辅助面板管理界面。
- 使用 `nexus_capture_account` 录入当前已登录账号的 OAuth 快照。
- 使用 `nexus_switch_account` 切换到目标账号并自动经 `CodexProxyGuard` 代理重启 AGY。
- 配对密钥（`clientToken`）仅通过面板内 app-only 工具展示与复制，不会暴露给模型上下文。
