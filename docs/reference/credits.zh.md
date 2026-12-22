# 致谢

ARTEX-claude-bughunter-kai 建立在两个上游项目之上。从 planner、worker 到沙箱、流量捕获，
几乎所有功能都来自上游。本页说明各部分出自谁之手。

## ARTEX

[**BaaRai/ARTEX**](https://github.com/BaaRai/ARTEX) 是本仓库所基于的自托管多 agent
渗透测试平台。它最初由 [Autumn-27](https://github.com/Autumn-27) 开发，现由
[BaaRai](https://github.com/BaaRai) 作为开放的社区项目维护，并有
[众多贡献者](https://github.com/BaaRai/ARTEX/graphs/contributors)参与。

下面这些都来自 ARTEX：
- 引擎：planner、worker、探索图和资产图；
- 工具与技能；
- 容器沙箱和出网代理；
- 审批与拦截规则；
- 流量捕获与取证；
- Web 控制台；
- 本站的大部分文档。

agent 循环所用的 [Norma](https://github.com/BaaRai/Norma) 库也出自他们之手。ARTEX 采用
[GNU AGPL-3.0](https://github.com/BaaRai/ARTEX/blob/main/LICENSE) 许可证。

本站来自 ARTEX 的页面，末尾都有一段注明出处的说明，并链接回原项目。

## Claude 订阅桥接

[**cos7/ARTEX-claude-bughunter**](https://github.com/cos7/ARTEX-claude-bughunter) 由
[cos7](https://github.com/cos7) 开发，加入了让 ARTEX 跑在个人 Claude 订阅上的 `claude-oauth`
格式，包括：

- 驱动 Claude Agent SDK 的 Node.js sidecar 及其通信协议；
- Go 侧的 provider：历史哈希、会话重建、拒答处理；
- 用量窗口快用完时暂停任务的额度挂起机制；
- 仪表盘用量面板和 profile 配置界面；
- 桥接相关的文档、设计说明和示意图。

本仓库 fork 自 cos7 的仓库，并跟随其 main 分支更新；cos7 那边则定期合并 ARTEX 上游。

## 本分支

在这两个项目的基础上，[Unbenanntes/ARTEX-claude-bughunter-kai](https://github.com/Unbenanntes/ARTEX-claude-bughunter-kai)
新增了以下内容：
- [2026 年 12 月安全审查](../security/security-review-2026-12.zh.md)；
- 据此做的[安全加固改动](../security/hardening-changes.zh.md)；
- 这个文档站本身，包括：
  - 重新整理的文档结构；
  - 恢复的上游 README 页面；
  - Bug bounty 安全配置指南；
  - 中文翻译。

名字里的 *Kai*（改）意为"改版"。

## 使用的项目

- Anthropic 的 [Claude Agent SDK](https://code.claude.com/docs/en/agent-sdk/overview) 和
  Claude Code：桥接靠它们运行。
- [Astro](https://astro.build) 和 [Starlight](https://starlight.astro.build)：用于构建本站；
  [Mermaid](https://mermaid.js.org)：用于绘制图表。
- ARTEX 自带的开源安全工具：致谢见上游的
  [参考与先行项目](legal.md#references-and-prior-art)。

## 许可证

本分支与 ARTEX 一样采用 AGPL-3.0 许可证。条款、允许的用途以及修改和部署时需要履行的义务，
见[许可证与免责声明](legal.md)。
