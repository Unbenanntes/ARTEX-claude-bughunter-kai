# 概览

ARTEX 是一个自托管、由 LLM 驱动的渗透测试平台。planner 把目标拆成 intent，worker 在每个任务独立的容器里用真实工具执行，结果写回两张相互关联的图：一张记录对目标已知的情况，一张记录测试的进展。每条发现都可以附上证明它的请求和响应，每个自主动作都要经过范围规则、审批关卡和预算。整体循环见[工作原理](how-it-works.md)，其余功能见[功能一览](features.md)。

> [!WARNING]
> **仅限授权测试**
> ARTEX 会对真实系统运行真实的攻击工具。只能用于你拥有或已获得明确书面授权的系统，并且不要超出授权范围。详见[许可证与免责声明](../reference/legal.md)。

## 本分支增加了什么

本仓库 fork 自 [cos7](https://github.com/cos7) 的 [cos7/ARTEX-claude-bughunter](https://github.com/cos7/ARTEX-claude-bughunter)，后者基于 [ARTEX](https://github.com/BaaRai/ARTEX)（最初由 [Autumn-27](https://github.com/Autumn-27) 开发，现由 BaaRai 及贡献者维护）。上游 ARTEX 的每次模型调用都走按 token 计费的 API Key；本分支增加了一种 LLM 格式 `claude-oauth`，让 ARTEX 可以跑在个人 Claude 订阅上：

- **Claude 订阅桥接。** planner、worker、主 agent 和 chat 都可以用 `claude setup-token` 拿到的令牌运行。订阅令牌只能通过 Claude Code 二进制使用，所以 Go 服务通过 stdio（JSON Lines）与一个 Node.js sidecar 通信，sidecar 里跑 [Claude Agent SDK](https://code.claude.com/docs/en/agent-sdk/overview) 和原版 `claude` CLI。Claude Code 的内置工具全部关闭，模型只能看到 ARTEX 自己的工具，所有命令仍在 ARTEX 的沙箱里执行。
- **额度用完就等，不切换。** 任一用量窗口达到 90%、耗尽或开始计入付费额外用量时，任务在当前回合结束后暂停、冻结超时计时，窗口重置后自动恢复。订阅 profile 上的工作永远不会切到付费的 API profile。
- **用量面板。** 仪表盘显示每个令牌 5 小时和每周窗口的用量，数据从普通响应附带的限流事件里被动读取。

工具、容器沙箱、审批、流量捕获等模型层之上的部分都和上游一致，常规 API Key profile 照常可用。完整说明见[用 Claude 订阅运行 ARTEX](../claude-oauth/index.zh.md)；与上游的其它差异见[本分支与上游的差异](../reference/fork-vs-upstream.md)。

![Bridge 部署视图：artex 容器里有面板、claude-bridge sidecar 和 Claude Code CLI；runner、每个任务的 worker 和出口代理以及 PostgreSQL 也在 Docker 里](../claude-oauth/diagrams/bridge-deployment.svg)

> [!NOTE]
> 用订阅登录运行 ARTEX 之前，请先阅读 Anthropic 的[法律与合规页面](https://code.claude.com/docs/en/legal-and-compliance)和你所属订阅的条款。拿不准就用 API Key profile。

## 适合谁用

- **漏洞赏金猎人和渗透测试人员**：希望有一个自主 agent 在项目范围内持续推进，每条发现都和证明它的流量绑定，并且更愿意用现有的 Claude 订阅而不是花 API 费用。
- **安全团队**：需要一个可自托管、可审计的 agent——单个 Go 二进制内嵌 Web 界面，加上 PostgreSQL、Docker 沙箱、审批和预算，除模型供应商外不依赖任何第三方服务。
- **研究者和贡献者**：对 agent 编排、沙箱或这座桥本身感兴趣。桥接的[架构设计](../claude-oauth/design.zh.md)和[通信协议](../../sidecar/claude-bridge/PROTOCOL.md)都有文档。

ARTEX 是给单个操作者或小团队用的自托管工具，不是托管服务；订阅桥接是用来跑你自己的订阅的，不是用来分享给其他用户的。

## 下一步

- [快速开始](quick-start.md)：用 Docker Compose 构建并启动、登录、接入 Claude 订阅。
- [Bug bounty 安全配置](bug-bounty-setup.zh.md)：第一次打真实目标之前，要检查的范围、审批、速率限制和取证设置。
- [安装指南](install.md)：所有安装方式、Docker Desktop、源码构建和故障排查。
- [沙箱](../security/sandbox.md)：命令如何隔离，隔离能防什么、不能防什么。
- [环境变量参考](../../.env.example)：`.env` 里的所有配置项。
