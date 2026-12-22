# 本分支与上游的差异

本仓库（[Unbenanntes/ARTEX-claude-bughunter-kai](https://github.com/Unbenanntes/ARTEX-claude-bughunter-kai)）fork 自 [cos7/ARTEX-claude-bughunter](https://github.com/cos7/ARTEX-claude-bughunter)；后者在上游 [BaaRai/ARTEX](https://github.com/BaaRai/ARTEX) 的基础上加了 Claude 订阅桥接，并定期合并上游。本页列出与上游 ARTEX 的差异、如何合并上游更新，以及需要注意的地方。

这里没列出的部分（planner/worker 循环、工具、沙箱、审批、流量捕获、技能、API）都是上游 ARTEX 原样。

## 有哪些不同

想看与最近一次合并的上游提交之间的精确差异，运行 `git diff --stat <上游提交> HEAD`（撰写本文时上游提交为 `f72dd7bb`）。改动分为以下几块。

### Claude 桥接 provider（Go）

新增 LLM 格式 `claude-oauth`，实现为一个驱动 sidecar 的 provider，原理见[架构设计](../claude-oauth/design.zh.md)。

- `agent/claude_bridge.go`：provider 本体；决定续接会话、重建会话还是一次性调用，并映射 sidecar 的事件和错误。
- `agent/claude_bridge_history.go`：历史归一化、消息摘要、文字记录重放。
- `agent/claude_bridge_process.go`：sidecar 进程生命周期、按会话的事件队列、会话上限与空闲回收、环境变量过滤。
- `agent/claude_bridge_quota.go`、`agent/claude_bridge_usage.go`：按令牌的额度挂起，以及仪表盘面板背后的用量读数。
- `agent/claude_bridge_refusal.go`：safeguard 拒答后把对话切到 `claude-opus-5`。
- `agent/claude_bridge_models.go`：模型列表（Anthropic Models API，失败时退回 CLI 的列表）。
- 在 `agent/provider.go`（格式常量、不需要 API Key）、`agent/planner_progress.go`、`agent/session_affinity.go`、`llmpool/pool.go` 和 `llmpool/health.go`（固定在 profile 上的错误不做故障转移、不触发熔断）里的小改动。

### Node sidecar

新增 `sidecar/claude-bridge/`：一个 TypeScript 程序，运行 [Claude Agent SDK](https://code.claude.com/docs/en/agent-sdk/overview) 和 Claude Code CLI，通过进程内 MCP 服务器暴露 ARTEX 的工具，经 stdio JSON Lines 与 Go 通信。协议见 [PROTOCOL.md](../../sidecar/claude-bridge/PROTOCOL.md)；测试用一个脚本化的替身（`test/fake.ts`）代替 SDK。

### 服务端：额度等待、用量接口、profile 处理

- `server/task_llm_wait.go`：订阅窗口被挂起时，任务在检查点等待，重启后依然有效，到期自动恢复，或在操作者保存任务 LLM 设置时恢复。
- `server/claude_usage.go`：供仪表盘面板使用的 `GET /api/llm/claude-usage`。
- `server/claude_oauth.go`、`server/server_mgmt.go`：保存和校验 `claude-oauth` profile，以及模型列表（经 profile 代理请求 Anthropic Models API）。
- 在 `server/task_llm.go`、`engine.go`、`engine_timeout.go`、`goals.go`、`scheduler.go`、`server.go`、`manager.go`、`llmpool.go`、`llm_affinity.go`、`task_resolution.go` 和 `dto.go` 里的接入点。
- `server/env_scrub.go`：把 `CLAUDE_CODE_OAUTH_TOKEN` 加入启动时从服务器环境中剥除的密钥列表，任何子进程都继承不到 Claude 登录。

### 数据库：独立的 fork 迁移序列

上游在 `db/migrations/` 里给迁移编号时并不知道本分支的存在，fork 的迁移放在那里会和上游下一个编号撞车。所以 fork 的 DDL 放在 `db/migrations_fork/`，从 `0001` 起独立编号，记录在自己的表 `fork_schema_migrations` 里（`db/migrate_fork.go`）。启动时先跑上游序列，再跑 fork 序列，校验和规则一样，出错即停。

| fork 迁移 | 作用 |
|---|---|
| `0001_claude_oauth_profiles.sql` | 在 `llm_profiles.format` 的 CHECK 约束里加上 `claude-oauth` |
| `0002_task_llm_waits.sql` | 建 `task_llm_waits` 表（等待订阅窗口重置的任务） |

`db/schema.sql` 里也有同样的改动，因为它每次启动都会幂等地执行一遍。早期的 fork 版本曾把这两个迁移以上游编号 `0030` 和 `0031` 发布；启动时会把它们从 `schema_migrations` 一次性搬到 `fork_schema_migrations`（`adoptLegacyForkMigrations`），版本号和文件名都匹配才搬，真正属于上游的 `0030` 不受影响。查询代码在 `db/task_llm_wait.go`。CI（`.github/workflows/ci.yml`）的 SQL 脚本检查也会执行 `db/migrations_fork/*.sql`。

### Web 界面

- LLM profiles 页面（`web/src/app/(main)/system/llm/`）新增 **Claude OAuth** 格式，带只写的 `CLAUDE_CODE_OAUTH_TOKEN` 字段和基于 Models API 的模型选择器，并隐藏不适用的字段。
- 仪表盘新增 **Claude subscription usage** 面板（`dashboard/_components/claude-usage-card.tsx`）。
- 任务等待时，任务详情页显示 **Subscription limit · resumes `<time>`**。
- `web/src/lib/api.ts`、`web/src/lib/types.ts` 和各语言的翻译文件加了相应的字段和文案。

### Dockerfile

新增 `claude-bridge` 构建阶段编译 sidecar 的 TypeScript。运行阶段把 sidecar 的生产依赖装到 `/app/claude-bridge`（同时带上镜像平台对应的 Claude Code 二进制），删掉用不到的 musl 版本，并执行一次 `claude --version`，二进制缺失或跑不起来时构建直接失败。

### 仓库布局

仓库根目录只保留惯例上放在根目录的文件（README、LICENSE、`go.mod`、`docker-compose.yml`、`.env.example`、`config.example.json` 等）。上游根目录里的文件更多，本分支做了如下移动：

| 上游路径 | 本分支 |
|---|---|
| `Dockerfile`、`Dockerfile.{runner,worker,egress-proxy,jepa,mcp-rea}`、`requirements-bbot*.lock` | `docker/`（文件名不变；构建上下文仍是仓库根目录） |
| `docker-compose.{desktop,orbstack,selinux,sandbox,egress,ghidra,jepa}.yml` | `deploy/compose/<名称>.yml`，和以前一样叠加在 `-f docker-compose.yml` 之后 |
| `docker-compose.ghcr.yml` | `deploy/compose/ghcr.yml`，用 `docker compose --project-directory . -f deploy/compose/ghcr.yml` 运行 |
| `docker-compose.bench.yml` | 已删除（它引用的文件不在仓库里） |
| `install.sh`、`update.sh`、`start.sh`、`start.bat`、`reset-password.sh`、`dev.sh`、`build.sh` | `scripts/`（在仓库根目录用 `scripts/<名称>` 运行；release 压缩包和镜像里 `start.sh` 仍在二进制旁边） |
| `screenshots/` | `docs/assets/screenshots/` |
| `egress-guard/` | `deploy/egress-guard/` |
| `INSTALL.md`、`RSI.md`、`docs/*.md` | `docs/` 下的各栏目（见下文"文档"） |

Go 包保留在根目录，与上游位置一致，合并上游代码时不需要改 import 路径。

### 内置的 Norma（`third_party/`）

上游通过 Go 模块代理获取 Norma agent 库（`go.mod` 里用 `replace` 指向 `github.com/BaaRai/Norma v0.4.14`）。本分支改为在仓库里维护一份打过补丁的副本：

- [`third_party/norma`](../../third_party/norma/PATCHES.md) 是逐字节导入的 Norma v0.4.14，之后每个修复单独一个提交，覆盖 [2026 年 12 月 Norma 审查](../security/norma-review-2026-12.zh.md)中的发现（N1–N5、N9–N12、N14），并移植了上游 Autumn-27/Norma 的进程组终止和内存看门狗。`go.mod` 保留 `require github.com/Autumn-27/norma v0.4.11`，并用 `./third_party/norma` 替换。
- [`third_party/vt10x`](../../third_party/vt10x/PATCHES.md) 是 Norma 交互式 shell 使用的终端模拟器，打了补丁，恶意转义序列不再能让它崩溃或卡死。两个 `go.mod` 都把 `github.com/hinshun/vt10x` 替换成它。
- `third_party/norma/PATCHES.md` 列出每个补丁（对应发现、改动、文件、能否提交给上游），以及如何同步更新的 Norma 版本。需要 Norma 的 Docker 构建阶段会在 `go mod download` 之前复制 `third_party/`（有测试检查），CI 在这两个模块里分别运行 `go vet` 和 `go test -race`，仓库的 `gofmt` 检查跳过 `third_party/`，让内置文件保持上游原样。
- 运维可见的变化：本地 stdio MCP 服务器现在只继承白名单内的环境变量（`server/execenv_unix.go` 里的执行者白名单）加上为它配置的变量，它需要的 token 必须写在 MCP 配置里，而不是服务器的环境变量里。

### 文档

- `README.md` 和 `README.zh.md` 改成本分支的简短入口。上游很长的 README 被拆成了本站的若干页面（[工作原理](../getting-started/how-it-works.md)、[功能一览](../getting-started/features.md)、[配置](../operations/configuration.md) 等）。
- 文档按栏目整理到 `docs/` 下，并发布为本站（`site/`，Astro Starlight）。上游的文件换了位置，比如 `INSTALL.md` 现在是 [docs/getting-started/install.md](../getting-started/install.md)。
- 新增页面：[Claude 订阅桥接](../claude-oauth/index.zh.md)栏目下的所有页面、本页，以及安全审查相关页面。

## 安全加固（本分支）

见[安全加固改动](../security/hardening-changes.zh.md)。

## 合并上游

remote 的配置如下：

| Remote | 仓库 | 用途 |
|---|---|---|
| `origin` | `Unbenanntes/ARTEX-claude-bughunter-kai` | 本分支，推送到这里 |
| `upstream` | `cos7/ARTEX-claude-bughunter` | 本分支跟随的桥接 fork，它会合并 `BaaRai/ARTEX` |

用 `git remote -v` 确认。合并新改动：

```bash
git fetch upstream
git log --oneline HEAD..upstream/main   # 看有哪些新提交
git log -p HEAD..upstream/main          # 运行之前先读改动
git merge upstream/main
```

如果想直接跟上游 ARTEX，不等 cos7 的 fork 合并，可以把它加成第三个 remote，用同样的方式合并：

```bash
git remote add artex https://github.com/BaaRai/ARTEX.git
git fetch artex
git merge artex/main
```

合并之后：

1. **按路径解决冲突。** 上游仍然写旧路径（`INSTALL.md`、`docs/<name>.md`、长版 `README.md`、根目录的 `Dockerfile*`、`docker-compose.*.yml` 叠加文件和脚本，见[仓库布局](#仓库布局)）。上游在旧位置新增的文件应放到对应的新目录；上游新增的测试如果读取了已移动的文件，要更新其中的路径。Git 的重命名检测通常能把修改带到移动后的文件上；带不过来时，手动把改动应用到新位置，并保留本分支的简短 README。然后运行 `cd site && npm run check`：`docs/` 下有新的 Markdown 没登记到 `site/scripts/manifest.mjs` 时会报错。
2. **格式 CHECK 里要保留 `claude-oauth`。** 如果上游改了 `db/schema.sql` 里的 `llm_profiles_format_check`（比如加了新格式），合并后的约束仍必须包含 `claude-oauth`，并且要新增一个 fork 迁移重新声明它。
3. **不要把 fork 迁移放进 `db/migrations/`。** 新的 fork DDL 放在 `db/migrations_fork/`，用下一个 fork 编号。
4. **保留 Norma 的 replace。** 如果上游在 `go.mod` 里升级了 Norma，保留 `replace github.com/Autumn-27/norma => ./third_party/norma`，按 `third_party/norma/PATCHES.md` 的说明同步内置副本，不要改回代理上的模块。
5. **重新构建并测试。** `go build ./... && go test ./agent ./llmpool ./db ./server`（数据库测试需要 `ARTEX_PG_DSN`），`cd sidecar/claude-bridge && npm ci && npm test && npm run build`，然后按[快速开始](../getting-started/quick-start.zh.md#3-构建并启动)重新构建镜像。
6. **先审再跑。** ARTEX 握有你的 LLM 凭据，还会启动攻击工具。合并进来的东西要读一遍，尤其是 `Dockerfile*`、`docker-compose*.yml`、runner、技能，以及任何在宿主机上执行的东西。

## 注意事项

### 上游的构建不含桥接

上游文档里的几条安装和更新路径装的是上游 ARTEX，不是本分支：

- 预构建的 GHCR 镜像（`ghcr.io/baarai/artex*`、`deploy/compose/ghcr.yml`）。
- [上游 Releases](https://github.com/BaaRai/ARTEX/releases) 里的 release 压缩包。
- 可选的更新提示（`ARTEX_UPDATE_CHECK=1`），它报告的是**上游**的新版本。

这些都不含 `claude-bridge` sidecar 和 fork 迁移，`claude-oauth` profile 在它们上面用不了，请从本仓库源码构建。`scripts/update.sh` 在这方面没问题：它只从当前分支跟踪的 remote（通常是 `origin`，也就是本分支）执行 `git pull --ff-only` 并在本地重新构建，不会合并上游。它的本地构建选项不会重建 sidecar，需要自己在 `sidecar/claude-bridge` 下执行 `npm ci && npm run build`。详见[备份与更新](../operations/backups-and-updates.md)。

### 存在 claude-oauth profile 时无法降级到上游

上游的 `db/schema.sql` 每次启动都会执行，并重新创建不含 `claude-oauth` 的 `llm_profiles_format_check`。只要数据库里还有 `claude-oauth` profile，添加这个约束就会失败，上游构建无法在这个数据库上启动。回退到上游构建之前，先删除或改掉这些 `claude-oauth` profile。

在让上游构建连接一个用过本分支的数据库之前，先备份，然后在 Web 界面里删掉所有 `claude-oauth` profile（或改成其它格式）。本分支留下的其它东西——`task_llm_waits` 和 `fork_schema_migrations` 两张表——上游会直接忽略。
