<div align="center">

<img src="web/public/logo.svg" width="84" alt="ARTEX logo" />

# ARTEX-claude-bughunter-kai

让 [ARTEX](https://github.com/BaaRai/ARTEX) 直接跑在 Claude 个人订阅上，替代按量计费的 API Key。名字里的 *Kai*（改）表示这是经过加固、补全文档的改版。

**[中文文档](https://unbenanntes.github.io/ARTEX-claude-bughunter-kai/zh-cn/)** · [English docs](https://unbenanntes.github.io/ARTEX-claude-bughunter-kai/) · [English README](README.md) · [上游 ARTEX](https://github.com/BaaRai/ARTEX)

</div>

---

[ARTEX](https://github.com/BaaRai/ARTEX) 是自托管的多 Agent 渗透测试平台：planner 把目标拆成 intent，worker 在每个任务独立的容器里用真实工具执行，每条发现都和证明它的流量绑定。上游所有模型调用都走 API Key。本分支加了一种 `claude-oauth` 模型格式，让 planner、worker、主 agent 和 chat 都能用 `claude setup-token` 拿到的订阅凭据运行，消耗算进订阅自带的 5 小时和每周额度窗口。Go 通过 stdio JSON Lines 与一个 Node.js sidecar 通信，sidecar 里跑 [Claude Agent SDK](https://code.claude.com/docs/en/agent-sdk/overview) 和原版 `claude` CLI；Claude Code 的内置工具全部关闭，命令照旧在 ARTEX 沙箱里跑。额度窗口快用完时，任务会暂停、等重置后自行恢复，不会切到付费的 API 配置。

![部署视图](docs/claude-oauth/diagrams/bridge-deployment.svg)

本仓库是 [Unbenanntes/ARTEX-claude-bughunter-kai](https://github.com/Unbenanntes/ARTEX-claude-bughunter-kai)，fork 自 [cos7/ARTEX-claude-bughunter](https://github.com/cos7/ARTEX-claude-bughunter)——Claude 订阅桥接由后者在 [BaaRai/ARTEX](https://github.com/BaaRai/ARTEX) 之上实现。

> 使用前请自行阅读 Anthropic [法律与合规条款](https://code.claude.com/docs/en/legal-and-compliance)及所属订阅协议；有顾虑可在面板中改配常规 API Key。

## 快速开始

需要 Docker（含 Compose v2、Buildx），并在任意有浏览器的机器上装好 Claude Code CLI 用于生成令牌。

```bash
git clone https://github.com/Unbenanntes/ARTEX-claude-bughunter-kai.git
cd ARTEX-claude-bughunter-kai
cp .env.example .env
# 编辑 .env：填入 POSTGRES_PASSWORD（openssl rand -hex 24）和 ARTEX_RUNNER_TOKEN（openssl rand -hex 32）

docker compose build artex artex-runner
docker compose --profile build-only build artex-worker artex-egress-proxy
docker compose up -d
```

在 Windows 或 macOS 的 Docker Desktop 上，用 `docker compose -f docker-compose.yml -f deploy/compose/desktop.yml up -d` 启动，之后的 compose 命令也要带上这两个 `-f`。

启动后：

1. `docker compose logs artex | grep -i "setup token"` 查看初始化口令，打开 `http://localhost:8787` 设好密码。
2. 在有浏览器的机器上运行 `claude setup-token`，复制 `sk-ant-oat01-...` 令牌。
3. 进入 **LLM → Model profiles → Create**，Format 选 **Claude OAuth**，填入令牌，点 **Test connection** 测试后在卡片上点 **Set as active**。

请从本仓库源码构建：上游的 GHCR 镜像和 release 二进制不含桥接。完整步骤见[快速开始](docs/getting-started/quick-start.zh.md)；第一次打真实目标前请先读[Bug bounty 安全配置](docs/getting-started/bug-bounty-setup.zh.md)。

## 文档

文档站：**https://unbenanntes.github.io/ARTEX-claude-bughunter-kai/zh-cn/**。同样的页面也在 [`docs/`](docs/) 下：

- 入门：[概览](docs/getting-started/overview.zh.md) · [快速开始](docs/getting-started/quick-start.zh.md) · [安装指南](docs/getting-started/install.md) · [Bug bounty 安全配置](docs/getting-started/bug-bounty-setup.zh.md) · [工作原理](docs/getting-started/how-it-works.md) · [功能一览](docs/getting-started/features.md)
- Claude 订阅桥接：[使用说明](docs/claude-oauth/index.zh.md) · [架构设计](docs/claude-oauth/design.zh.md) · [实现笔记](docs/claude-oauth/implementation-notes.zh.md) · [sidecar 协议](sidecar/claude-bridge/PROTOCOL.md)
- 安全：[沙箱](docs/security/sandbox.md) · [安全策略](SECURITY.md) · [安全加固改动](docs/security/hardening-changes.zh.md)
- 运维：[运维](docs/operations/index.md) · [配置](docs/operations/configuration.md) · [备份与更新](docs/operations/backups-and-updates.md) · [故障排查](docs/operations/troubleshooting.md)
- 参考：[环境变量](.env.example) · [本分支与上游的差异](docs/reference/fork-vs-upstream.zh.md) · [许可证与免责声明](docs/reference/legal.md) · [更新日志](CHANGELOG.md)

## 代码位置

桥接相关代码集中在 `agent/claude_bridge*.go`、`sidecar/claude-bridge/`（协议见 [PROTOCOL.md](sidecar/claude-bridge/PROTOCOL.md)）、`server/task_llm_wait.go`、`server/claude_usage.go`，分支专属迁移放在独立的 `db/migrations_fork/` 下、使用单独的记录表，以避免合并上游时撞号。文档站由 `site/`（Astro Starlight）从 `docs/` 生成。ARTEX 本身见[架构](docs/development/architecture.md)、[沙箱](docs/security/sandbox.md)、[运维](docs/operations/index.md)；本分支改了什么见[本分支与上游的差异](docs/reference/fork-vs-upstream.zh.md)。

## 致谢

- [**ARTEX**](https://github.com/BaaRai/ARTEX)：平台本身，最初由 [Autumn-27](https://github.com/Autumn-27) 开发，现由 [BaaRai](https://github.com/BaaRai) 及[贡献者](https://github.com/BaaRai/ARTEX/graphs/contributors)维护，这里几乎所有功能都来自它。
- [**cos7/ARTEX-claude-bughunter**](https://github.com/cos7/ARTEX-claude-bughunter)：由 [cos7](https://github.com/cos7) 开发的 Claude 订阅桥接（sidecar、provider、额度挂起、用量面板）。本仓库 fork 自它。

详见[致谢](docs/reference/credits.zh.md)。

## 许可证

AGPL-3.0（[LICENSE](LICENSE)）。仅限对自有或已获明确授权的目标做测试。
