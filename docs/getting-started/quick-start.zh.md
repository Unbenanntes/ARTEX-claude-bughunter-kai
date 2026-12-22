# 快速开始

本页用 Docker Compose 把 ARTEX 跑起来并接入 Claude 订阅，只走最短路径；所有安装方式、源码构建和故障排查见[安装指南](install.md)。

> [!WARNING]
> **第一次打真实目标前必读**
> 默认配置适合在靶场里用。在把 ARTEX 对准漏洞赏金项目或任何真实目标之前，请先看完[Bug bounty 安全配置](bug-bounty-setup.zh.md)：范围、审批、速率限制和项目规则都要先设好。

## 前置条件

- **Docker**：Docker Engine 24+，带 **Compose v2** 和 **Buildx** 插件（Windows、macOS 上的 Docker Desktop 自带）。可以用 `docker compose version` 和 `docker buildx version` 确认。
- **Claude Code CLI**：装在任意一台有浏览器的机器上，用 `claude setup-token` 生成订阅令牌。不必是运行 ARTEX 的那台机器，容器里自带 Claude Code 二进制。
- **空闲端口**：`127.0.0.1` 上的 `8787`（Web 控制台）和 `8788`（流量录制代理）。
- `git` 和 `openssl`（或其它能生成随机十六进制串的工具）。

## 1. 克隆仓库

```bash
git clone https://github.com/Unbenanntes/ARTEX-claude-bughunter-kai.git
cd ARTEX-claude-bughunter-kai
```

> [!NOTE]
> **请从本仓库源码构建**
> 不要用 `deploy/compose/ghcr.yml`、预编译的 release 二进制或上游的一键安装路径。它们拉的是上游 [ARTEX](https://github.com/BaaRai/ARTEX) 的构建（`ghcr.io/baarai/artex`），没有 `claude-bridge` sidecar，也没有本分支的数据库迁移，所以不会有 Claude OAuth 格式。详见[本分支与上游的差异](../reference/fork-vs-upstream.zh.md)。

## 2. 配置 `.env`

```bash
cp .env.example .env
openssl rand -hex 24   # 用作 POSTGRES_PASSWORD
openssl rand -hex 32   # 用作 ARTEX_RUNNER_TOKEN
```

打开 `.env`，把两个值填进去：

```ini
POSTGRES_PASSWORD=<openssl rand -hex 24 的输出>
ARTEX_RUNNER_TOKEN=<openssl rand -hex 32 的输出>
```

- `POSTGRES_PASSWORD` 是数据库密码，替换掉占位值 `change-me-please`。
- `ARTEX_RUNNER_TOKEN` 是面板和 `artex-runner` 之间的共享密钥。`.env.example` 里故意留空，为空时 Compose 拒绝启动。要粘贴具体的值：Compose 不会执行 `.env` 里的命令，所以 `ARTEX_RUNNER_TOKEN=$(openssl rand -hex 32)` 这种写法不行。

不要把 `CLAUDE_CODE_OAUTH_TOKEN`（或任何 Claude 令牌）写进 `.env`。订阅令牌只保存在 Web 界面里加密的 LLM profile 中；这个环境变量在启动时会被忽略并清除。其它配置项见[环境变量参考](../../.env.example)。

## 3. 构建并启动

```bash
docker compose build artex artex-runner
docker compose --profile build-only build artex-worker artex-egress-proxy
docker compose up -d
```

两条 `build` 命令都必须执行。`artex-worker` 和 `artex-egress-proxy` 是 runner 按任务临时拉起的镜像，`docker compose up -d --build` 不会构建它们，第一个任务就会报 `No such image: artex-egress-proxy:local`。

第一次构建比较慢：要编译 Go 服务、Next.js 界面和 `claude-bridge` sidecar，并安装对应平台的 Claude Code 二进制。

### Docker Desktop（Windows 和 macOS）

Docker Desktop 的 bind mount 保留不了 ARTEX 启动隔离自检要求的文件属主，`artex` 会反复重启（`self-test failed`）。照样执行上面两条 `build`，然后叠加 Desktop overlay 启动，让运行时目录改用命名卷：

```bash
docker compose -f docker-compose.yml -f deploy/compose/desktop.yml up -d
```

之后的 `up`、`down`、`ps`、`logs` 命令也要一直带上 `-f docker-compose.yml -f deploy/compose/desktop.yml`。也可以在 `.env` 里加一行 `COMPOSE_FILE=docker-compose.yml:deploy/compose/desktop.yml`（Windows 上把 `:` 换成 `;`），之后直接用 `docker compose` 就会同时加载两个文件。

## 4. 首次登录

服务初始化时会打印一次性的初始化口令（setup token）：

```bash
docker compose logs artex | grep -i "setup token"
```

打开 `http://localhost:8787`，在 `/setup` 页面粘贴口令，设置管理员密码。确认服务正常：

```bash
docker compose ps
curl -sS http://127.0.0.1:8787/api/health   # {"ok":true}
```

控制台默认只绑定在宿主机的 `127.0.0.1:8787`。要从其它机器访问，见[安装指南](install.md#accessing-the-console-from-another-machine)。

## 5. 创建 Claude OAuth profile

1. 在有浏览器的机器上运行 `claude setup-token`，登录后复制打印出的令牌（`sk-ant-oat01-...`）。
2. 在 ARTEX 侧边栏（AI & Tools 下）打开 **LLM**，进入 **Model profiles → Create**，Format 选 **Claude OAuth**。
3. 把令牌粘贴到 `CLAUDE_CODE_OAUTH_TOKEN`。这个字段只写不读。
4. 保留默认值（模型 `opus`、effort `high`），或者换成别的模型和强度。
5. 点 **Test connection**，再在 profile 卡片上点 **Set as active**。新建的 profile 不会自动激活。

如果并行 worker 太多、额度窗口掉得太快，可以用同一个令牌再建一个模型为 `sonnet` 的 Claude OAuth profile，绑给 worker agent。窗口接近上限时，任务会自动暂停，重置后自行恢复，见[额度挂起](../claude-oauth/index.zh.md#额度耗尽挂起与自动恢复)。

想用 API Key？建一个 `anthropic` 或 OpenAI 兼容格式的 profile 即可，其余用法完全一样。

## 6. 跑第一个任务

先拿一个你自己控制的目标练手，比如故意留有漏洞的靶场应用，不要一上来就打真实目标。

1. 打开 **Tasks**，点 **New task**。
2. 在描述（description）里写清目标和范围，在目标（goal）里写这个任务要达成什么。
3. 点 **Create**。planner 会分解目标，worker 开始在各自的容器里执行 intent。
4. 在任务详情页跟进：探索图、worker 对话记录、捕获的流量、等你审批的操作，以及附带证据的发现。

任务运行时，仪表盘的 **Claude subscription usage** 面板会显示每个窗口还剩多少额度。

## 下一步

- [Bug bounty 安全配置](bug-bounty-setup.zh.md)：为真实项目配置 ARTEX。
- [用 Claude 订阅运行 ARTEX](../claude-oauth/index.zh.md)：profile 选项、额度挂起、拒答回退和桥接的限制。
- [安装指南](install.md)：更新、备份和故障排查。
