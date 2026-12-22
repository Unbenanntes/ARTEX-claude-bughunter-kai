# 安全加固改动

本分支在上游 [ARTEX](https://github.com/BaaRai/ARTEX) 和 [cos7/ARTEX-claude-bughunter](https://github.com/cos7/ARTEX-claude-bughunter) 的 claude-oauth bridge 之上带有一组安全加固改动。它们来自 [2026 年 12 月安全审查](security-review-2026-12.zh.md)，在 `security-hardening` 分支上完成。本页列出改了什么、为什么改，以及操作者需要做哪些调整。大多数改动不需要你做任何事；可能改变已有安装行为的改动列在最前面。

## 升级时检查这些

| 改动 | 你可能注意到的现象 | 怎么做 |
|---|---|---|
| Turbo 自动批准重新改为需要手动开启，任务**和** chat 会话都是 | 审批请求会等你处理，不再被自动通过 | 需要时按任务或会话打开 Turbo |
| Host 头白名单 | 用域名打开控制台时返回 `421 Misdirected Request` | 把这个域名写进 `ARTEX_ALLOWED_HOSTS`（Helm chart 会自动传入 `ingress.host`）。`localhost`、IP 字面量和单标签主机名始终可用 |
| 公开认证接口只接受 JSON | 用其它 `Content-Type` 登录的脚本收到 `415` | 发送 `Content-Type: application/json` |
| 录制代理拒绝未认证的远程客户端 | 宿主机上把 `127.0.0.1:8788` 设为代理的浏览器被拒绝 | 如果依赖这种用法，设置 `ARTEX_CAPTURE_PROXY_OPEN=1` |
| runner token 最小长度 | token 短于 16 个字符时 `artex` / `artex-runner` 拒绝启动 | 用 `openssl rand -hex 32` 生成 |
| scope 前缀 | 添加 `0.0.0.0/0`、宽于 `/8`（IPv4）或 `/16`（IPv6）的前缀，或与 loopback、link-local、metadata、面板自身网络重叠的前缀时返回 `400` | 只把你获准测试的具体主机或网段加进 scope |
| 隧道名称检查 | TLS SNI 或 HTTP `Host` 指向 scope 之外主机的隧道会被关闭（出网审计里记为 `deny_sni_mismatch` / `deny_host_mismatch`） | 如果这个名字确实在范围内，把它加进 scope |
| bridge 协议 v5 | 旧版 sidecar 构建在启动时被拒绝 | 重新构建镜像（`docker compose build artex`） |
| 拒答回退默认关闭 | 被 Claude 安全机制拒绝的回合直接失败，不再换到 `claude-opus-5`，也不会重试 | 设置 `ARTEX_CLAUDE_REFUSAL_FALLBACK=1` 恢复旧行为 |
| `.env.example` 里的运行预算 | 新建的 `.env` 把每个任务限制在 2000 次 LLM 调用 / 1.5 亿 token，每次 worker 运行限制在 150 次 / 1500 万 token | 长期项目可以调高或清空；已有的 `.env` 不受影响 |
| 更严格的 CSP | 把 `NEXT_PUBLIC_SSE_BASE` 设在其它源上的生产构建无法再连接 | 让事件流和控制台同源 |

## 范围与审批

- **Turbo 默认关闭**（`41fdc58b`、`e9579aea`）。上游提交 `782f13fd` 让任务在省略 `turbo` 时开启 Turbo，chat 会话自 #1608 起也默认开启。Turbo 会自动通过审批请求，再加上已批准域名的后缀匹配，可能在没有任何提示的情况下批准某个已批准项目里被排除的子域。现在对 `POST /api/tasks`、`spawn_task` 和 `POST /api/conversations` 来说，省略、null 或 false 都表示关闭，UI 默认值与之一致。
- **面板侧工具有硬性禁止列表**（`75a5d5c7`）。WebFetch、HTTP 自定义工具、wire 工具、目标指纹识别、目标健康检查、录制代理的 pinned leg 和共享浏览器导航都在面板进程里运行。它们的出网策略原来没有禁止列表，所以一条覆盖 loopback、metadata 或 Docker 网络的已批准 scope CIDR 就能为它们打开这些地址。现在无论 scope 怎么写，它们都拒绝 loopback、`0.0.0.0/8`、link-local 和 metadata 地址、NAT64 / 6to4 / Teredo 形式，以及面板自己接口所在的网络。
- **拒绝危险的 scope 前缀**（`98bd217e`）。task 和 company 的 scope 接口对宽于 `/8`（IPv4）或 `/16`（IPv6）的前缀、以及与禁止列表有重叠的任何前缀返回 `400`。
- **隧道名称检查**（`800749b2`）。出网代理放行 `CONNECT` 或 SOCKS5 目标后，会读取客户端发出的第一段数据：TLS ClientHello 的 SNI 或 HTTP/1 的 `Host`。这个名字既不是目标本身、也不在 scope 内时关闭隧道，这样就不能借共享 CDN 地址上的范围内主机访问范围外的站点。限制：TLS 内部的 `Host` 头、明文长连接隧道上的后续请求和 h2c prior-knowledge 都不检查。见[沙箱](sandbox.md)。

## 控制台与网络暴露

- **内容安全策略（CSP）**（`ea094a2b`）。每个响应现在都带 `default-src 'self'; script-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'`，外加原有的图片和 frame 规则。控制台页面按 SHA-256 只放行自己的内联脚本，因此脚本没有 `'unsafe-inline'`。会话 token 存在 `localStorage` 里；这条策略阻止注入的脚本加载代码，或用 `fetch` 把 token 发到别的源。
- **Host 白名单**（`ea094a2b`、`56d5c6e4`）。`Host` 不是 `localhost`、`*.localhost`、IP 字面量、单标签主机名，也不在 `ARTEX_ALLOWED_HOSTS` 里的请求会收到 `421`。这可以挡住 DNS rebinding 页面。
- **公开认证接口只接受 JSON**（`ea094a2b`）。`init`、`login` 和 `change-password`（以及带请求体的 `logout`）要求 `application/json`，所以跨站的 `text/plain` 表单提交不经过 CORS 预检就到不了这些接口。这可以防止恶意页面借登录限流把你锁在外面。
- **录制代理**（`30d8942d`）。没有任务凭据的客户端只允许从面板容器内部接入。其它容器和 Docker 宿主机都会被拒绝，除非设置 `ARTEX_CAPTURE_PROXY_OPEN=1`。
- **开发服务器只绑定 loopback**（`3c35b592`）。`scripts/dev.sh` 和 `npm run dev` 监听 `127.0.0.1`，`allowedDevOrigins` 不再接受任意 IP。
- **浏览器扩展**（`8a492252`）。拒绝把操作者 token 发给不是 loopback 的明文 `http://` 服务器。

## 凭据与数据

- **runner token 最小长度**（`72d9bc3d`）：至少 16 个字符。
- **worker 环境变量过滤**（`082c25db`）：在原有的 `ARTEX_*`、`*_KEY`、`*_TOKEN` 和 `PG*` 规则之外，`DATABASE_URL`、`*_DSN`、`*APIKEY*`、`*SECRET*`、`*PASSWORD*`、`*_PASS`、`*CREDENTIAL*`、`ANTHROPIC_*` 和 `OPENAI_*` 也会从传给 worker 的面板环境变量里删掉。
- **MITM CA**（`8eeecda9`）：新生成的 CA 只用于服务器认证（原来还包含代码签名、电子邮件保护和时间戳）。已有的 CA 会保留；删除 `data/traffic/_ca` 即可重新生成。永远不要把它导入系统或浏览器的信任库。
- **报告**（`ec7e9801`）：Markdown 导出里的单行字段（标题、发现名称、目标、备注）会被转义，目标植入的文本无法在查看器里注入 HTML、图片或链接。CSV 导出也会中和前导空白或换行之后的公式，以及全角的 `＝＋－＠`。
- **不再有占位的 Postgres 密码**（`dacd1d72`）：`.env.example` 里 `POSTGRES_PASSWORD` 留空，不设置的话 Compose 拒绝启动。
- **容器日志**（`a16432d1`）：daemon 使用 `json-file` 或 `local` 驱动时，runner 创建的容器会轮转日志（10 MB × 3）。

## Claude 订阅桥接

- **拒答回退改为可选**（`d2c87ecc`、`6c8a5657`）。不设置 `ARTEX_CLAUDE_REFUSAL_FALLBACK` 时，被拒的回合作为错误返回，任务路由的重试和 worker 的 `model_error` 重跑都不会再发一次，所以同一个账号上不会重复触发拒答。见 [bridge 指南](../claude-oauth/index.zh.md)。
- **卡住的回合会超时**（`f64df506`）。一个回合在流空闲超时内（3 分钟；收到第一帧前为 5 分钟）没有收到任何事件就会被放弃并重试，而不是让 worker 一直阻塞到任务结束。sidecar 现在会转发 keep-alive ping 和 CLI 的重试通知，长时间思考和退避不会误触发超时。这是协议版本 5。
- **关闭 CLI 的非必要流量**（`d372499f`）。sidecar 设置 `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`、`DISABLE_TELEMETRY`、`DISABLE_ERROR_REPORTING` 和 `DISABLE_AUTOUPDATER`。
- **进程生命周期**（`6cbc60fa`、`c935374a`）。sidecar 运行在独立的进程组里，每次 kill 都会连同 CLI 进程一起结束；事件行双向都限制在 64 MiB；sidecar 退出时保留最后几行 stderr；sidecar 启动慢不再阻塞其它所有会话。
- **图片类工具结果**（`ad3f8be7`）。非文本内容块（例如 base64 截图）会换成简短的占位文本，不再作为 JSON 文本发给模型。
- **输出上限**（`d673844e`）。修改 `max_output_tokens` 会重建会话，不再悄悄沿用第一次的值。

## 引擎健壮性

- **panic 隔离**（`1b4512dd`）。任务 goroutine 里的 panic 会连同调用栈记入日志，只让这个任务失败，不再让服务器和所有运行中的任务一起崩溃。
- **数据竞争**（`d8c65302`）。运行中修改任务的目标和 quiet mode 时，读取都在锁内进行。
- **错误不再被吞掉**（`50978817`）。领取工作时的数据库错误和调度器状态写入错误会记入日志，不再看起来像队列为空；调度器状态损坏时也不会再把每个已达成的目标重新触发一遍。
- **数据库超时**（`d836e68d`、`6c8a5657`）。除非 DSN 里已经设置，连接池会话默认 `idle_in_transaction_session_timeout=5min` 和 `lock_timeout=5min`；迁移和归档事务按设计不设等待上限。
- **planner 每轮超时**（`cecddd12`）。planner agent 的 `run_seconds`（默认 1200 秒）现在和 worker 一样，限制每一轮 planner 的时长。
- **调度器开销**（`0919d2ec`）。没有能触发的 trigger 时，不再每五秒加载一次工具调用的完整内容。

## 第二轮

第二轮跟进了 [Norma 审查](norma-review-2026-12.zh.md)和审查报告里的遗留项。

### 升级时检查这些（第二轮）

| 改动 | 你可能会注意到 | 怎么做 |
|---|---|---|
| 仓库布局 | Dockerfile 在 `docker/`，Compose 叠加文件在 `deploy/compose/`，运维脚本在 `scripts/` | 改用 `scripts/update.sh`、`-f deploy/compose/desktop.yml` 等，见[本分支与上游的差异](../reference/fork-vs-upstream.zh.md#仓库布局) |
| 默认任务截止时间 | 没有指定超时的任务会用 `ARTEX_DEFAULT_TASK_TIMEOUT_SECONDS`（`.env.example` 中为 4 小时） | 需要更长时间就填超时；在表单里填 0 或负数表示不设截止时间 |
| 持久化工具默认不绑定 | 新安装上 Auto agent 不能创建技能、自定义工具或 MCP 服务器 | 需要时在 系统 → 工具 里绑定 |
| 隧道内层检查 | 开启捕获时，worker 隧道里发往 scope 以外主机的请求返回 `403`（面板日志里是 `deny_inner_host_mismatch`）；worker 隧道不再不经录制地透传 | 如果该主机确实在范围内，把它加入 scope |
| 只能调用已提供的工具 | 调用模型本轮没有被提供的工具会被拒绝 | 不需要处理；收尾阶段和技能门控工具本来就应如此 |
| 有歧义的工具输入 | JSON 里重复出现某个键（或仅大小写不同）的工具调用会被拒绝 | 不需要处理 |

### 改动

- **录制代理检查隧道里的每个请求**（`e200db26`）。开启捕获时，录制代理把被拦截隧道里的每个请求都发往 CONNECT 目标的连接，不管 `Host` 或 `:authority` 是什么；TLS 里发出的绝对 `http://` URL 还会由面板直接拨号，沙箱 worker 因此能访问到面板的 loopback。worker 还能故意让某个主机进入不录制的透传。现在走策略路由的连接里每个请求都会按任务 scope 检查，绝对 URL 改走出网代理，worker 的隧道一律拦截。
- **默认任务截止时间**（`0967ba6d`）：通过 API、表单和 `spawn_task` 创建且没有指定超时的任务都使用 `ARTEX_DEFAULT_TASK_TIMEOUT_SECONDS`。操作者可以要求不设截止时间，agent 不行。
- **持久化工具默认不绑定**（`f7e3d373`）：新安装不再把 `create_skill`、`create_custom_tool`、`create_mcp` 及对应的 `update_*` 绑定给 Auto agent。
- **面板网关加入禁止列表**（`6fa1f110`）：面板的默认网关、Docker 宿主机（`host.docker.internal`、`gateway.docker.internal`、`host.containers.internal`）和 `172.17.0.1`。
- **ARTEX 侧的 Norma 缓解措施**（`499961a5`、`d34ee519`、`cfdc5970`、`20b0d03d`、`941cc64c`）：拒绝调用模型本轮没有被提供的工具（收尾阶段和延迟加载工具）；审批风险分数按工具的方式解码输入，有歧义的键直接拒绝；WebFetch 不再绕过代理重试；配额 429 响应体最多读取 1 MiB；`ARTEX_RUNNER_TOKEN` 和 `ARTEX_GHIDRA_API_KEY` 从环境中清理；网页搜索套上 ARTEX 的 panic 保护。还需要 Norma 修改的部分见 [Norma 审查](norma-review-2026-12.zh.md)。
- **整理仓库根目录**（`701318f4`）：见[仓库布局](../reference/fork-vs-upstream.zh.md#仓库布局)。

### 端到端验证

第二轮的代码用 Docker Compose 从本仓库部署，使用 Claude 订阅 profile（Sonnet），对一个隔离的 OWASP Juice Shop 跑了真实任务：关闭 Turbo，截止时间 20 分钟，预算设得很小。任务约 7 分钟完成，证明了 3 个 SQL 注入发现和 1 个暴露的 `/ftp` 目录，每个发现都绑定了录制的流量。agent 发出的所有请求都只访问了唯一在 scope 内的地址；从 worker 内部访问其他网站、面板、云 metadata 地址，以及 `Host` 不符的隧道，都被出网代理拒绝。同一部署上还验证了：启动时的隔离自检、首次设置与登录、Host 与 Content-Type 防护、CSP、录制代理拒绝外部客户端、scope 前缀防护，以及 `scripts/reset-password.sh`。

## 第三轮

第三轮修复了剩下的审查项，把 Norma 放进仓库并打了补丁，同时处理了[补充审查](supplementary-review-2026-12.zh.md)的发现。

### 升级时检查这些（第三轮）

| 改动 | 你可能会注意到 | 怎么做 |
|---|---|---|
| 控制台会话改用 HttpOnly cookie | 所有浏览器会被登出一次；`/api/auth/login` 不再返回 token | 重新登录。原来用登录 token 的脚本改用 API token |
| 受限 API token | 浏览器扩展和 `artex-mcp-server` 不应再使用会话 token | 在 系统设置 → API tokens 里为扩展创建 `traffic:ingest` token，为 `artex-mcp-server` 创建 `mcp` token |
| 部署在 HTTPS 反向代理后面 | 只有代理被信任时，会话 cookie 才带 `Secure` | 设置 `ARTEX_TRUSTED_PROXIES` |
| 共享浏览器改为独立容器 | `ARTEX_SHARED_BROWSER` 需要 `artex-browser` 镜像，并且必须属于某个任务 | 运行 `docker compose --profile browser build`；宿主机不支持非特权 user namespace 时设置 `ARTEX_BROWSER_CHROMIUM_SANDBOX=off` |
| 捕获的请求头加密存储 | 在流量里搜索 token 值，不会再从凭据类请求头里搜到；旧数据会在后台重新加密 | 备份时把 `data/traffic/`、数据库导出和密钥放在一起 |
| 本地 MCP 服务器 | 不再继承服务端的环境变量 | 把它需要的 token 写进它的 MCP 配置 |
| 跨任务工具 | 任务内的运行、由触发器启动的运行，只能读取本任务和它的来源任务 | 跨任务的工作请在任务外用 Auto agent 做 |

### 改动

- **控制台会话**（`0b6cdd8b`、`e18ebcad`）：改用 HttpOnly、SameSite=Strict 的 cookie（HTTPS 下为 `__Host-` 前缀并带 `Secure`）；用 cookie 认证的写请求必须带 `X-ARTEX-CSRF` 头，并且来自同源请求；页面加载时会删除并吊销旧的 `localStorage` token。API 客户端仍可使用 Bearer 头。
- **受限 API token**（`0b6cdd8b`、`a74b6784`）：`traffic:ingest`、`read` 和 `mcp` 三种；只保存 SHA-256，创建时只显示一次，可在界面里吊销；在权限中间件里强制检查。
- **共享浏览器容器**（`2c38ccfb`、`8c7e48b8`、`9f7c1076`）：Chromium 运行在 runner 为每个任务创建的容器里，只接入任务网络，并开启了自身的沙箱；面板只能通过 runner 转发的 DevTools 访问它。详见[沙箱](sandbox.md)。
- **捕获的请求头加密存储**（`9e22bc97`）：按列和行使用 AES-256-GCM 加密；凭据类请求头的值不再进入搜索索引。
- **worker 环境变量白名单**（`c8803d48`）。
- **跨任务边界**（`2e656c24`、`ee7bfacf`、`532ae875`、`06b9066b`）：intent 资产、编排工具、`list_companies` 和 `spawn_task` 的来源，都限制在本任务的 scope 和来源任务以内；Turbo 永远不会批准公司 scope。
- **Kubernetes**（`7838bcd5`、`57d1e47d`）：面板也知道集群网段；新增可选的 ResourceQuota。
- **Norma 放进仓库并打补丁**（`third_party/norma`、`third_party/vt10x`）：见[本分支已打的补丁](norma-review-2026-12.zh.md#本分支已打的补丁)。
- **Claude 桥接**（`066bae3d`）：调用会话没有提供的工具时返回错误，不再结束并重建会话。
- **不稳定的测试**（`d395f4ea`、`e4e30996`、`1ba05cb8`）。

## 同步上游（2026-12-22）

合并了 [BaaRai/ARTEX](https://github.com/BaaRai/ARTEX) 的 `f72dd7bb`（`521e0121` 之后的 127 个提交）。这些提交里的安全修复包括：代理、通知和 MCP 共用一份云元数据地址清单，拦截元数据地址的 6to4 写法，全局出网代理校验 TLS 证书，限制浏览器 MCP 的文件路径，以及更完整的流量凭据脱敏。

### 升级时检查这些（同步上游）

| 改动 | 你可能会注意到 | 怎么做 |
|---|---|---|
| runner 把 `./skills` 只读挂载进 worker | 沙箱里的命令能看到你自己的技能 | 不要在 `./skills` 里放机密。自己维护 Compose 文件的话，给 `artex-runner` 加上 `./skills:/app/skills:ro` |
| 校验全局出网代理的 TLS 证书 | 使用自签名证书的 `https://` 代理会连不上 | 换成受信任的证书，或在 `artex` 服务的环境变量里加上 `ARTEX_GLOBAL_EGRESS_PROXY_INSECURE_TLS=1` |
| 世界模型默认不再存档 | JEPA 叠加文件不再记录转移数据 | 需要保留时设置 `ARTEX_JEPA_RECORD=true` |
| `path_access` 请求 | LLM 审核可以批准任务 worker 容器内的额外目录；受保护的根目录一律拒绝 | 用 `GET /api/tasks/{id}/path-scope` 查看授权 |

### 合并时如何保留本分支的加固

- **控制台 CSP：** `ARTEX_FRAME_ANCESTORS` 只改变 `frame-ancestors`，脚本、连接和图片规则仍然生效。见[反向代理](../operations/reverse-proxy.md#embedding-the-console)。
- **共享浏览器：** 上游在面板里为每个任务新增的本机代理，只在不用沙箱时使用。`ARTEX_SANDBOX=required` 时，浏览器仍然运行在任务自己的容器里。
- **Claude 订阅 profile** 仍然不会切换到按 token 计费的 profile，上游新增的配置重载路径也一样。
- **报告标题** 同时应用上游的长度和换行规则，以及本分支的 Markdown 转义。
- **资产锚点**（`b5a4138a`）：见[补充审查](supplementary-review-2026-12.zh.md#跨任务数据访问)的 X7。

## 未修改

审查中有些发现属于设计决定，或需要更大的改造：

- `artex-runner` 仍然持有 Docker socket；它的 API 不能请求特权容器、宿主机挂载或指定镜像，并且位于 internal 网络上。
- 审批和拦截规则仍然只是正则报警线；网络范围由出网代理强制执行，不靠它们。
- 捕获的请求体和 URL 在流量 SQLite 数据库里仍不加密（请求头从第三轮起已加密）；数据目录权限为 `0700`。
- agent 循环库（[BaaRai/Norma](https://github.com/BaaRai/Norma)）后来单独做了审查，见 [Norma 审查](norma-review-2026-12.zh.md)。
