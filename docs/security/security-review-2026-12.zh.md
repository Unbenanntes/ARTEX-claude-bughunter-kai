# 2026 年 12 月安全审查

- 审查对象：fork 的 HEAD `901452dc`（与 [cos7/ARTEX-claude-bughunter](https://github.com/cos7/ARTEX-claude-bughunter) 的 main 一致）
- 上游基线：[BaaRai/ARTEX](https://github.com/BaaRai/ARTEX) `521e0121`；fork 改动 = `git diff 521e0121 901452dc`（102 个文件，+14962/−1741）
- 日期：2026-12-21
- 方法：7 个并行审查代理做只读静态审查，覆盖以下 7 个方向：
  1. fork 代码
  2. 供应链与后门
  3. Web/API
  4. 沙箱隔离
  5. 恶意输入解析
  6. 前端与外围组件
  7. 核心引擎质量

  关键结论由主审逐条打开源码复核（复核过的条目标「已复核」）。
- 局限：
  - 审查环境没有 Go 工具链，未编译、未运行测试，也没跑 govulncheck。
  - 外部核心依赖 `github.com/BaaRai/Norma v0.4.14`（agent 循环和 LLM 调用框架）不在仓库内，**未审查**。
  - ghcr 预构建镜像未审查。
  - 没有做动态测试。

审查发现的问题已在 `security-hardening` 分支上修复，改动清单见[安全加固改动](hardening-changes.zh.md)。

> [!NOTE]
> 本报告描述的是审查时（`901452dc`）的代码。每条发现下的「状态」说明它后来是否修复、对应哪些提交；文中的 `文件:行号` 也都指审查时的版本。

---

## 1. 总体结论

| 维度 | 结论 |
|---|---|
| **后门、恶意代码** | **没有发现**。fork 作者只改了 Claude OAuth bridge 相关代码，token 只会发往 `api.anthropic.com`；没有遥测外连，没有混淆代码 |
| **供应链卫生** | **很好**。基础镜像按 digest 固定，下载的工具校验 sha256，pip 用 `--require-hashes`，npm 用 `npm ci --ignore-scripts`，CI action 按 SHA 固定；sidecar 的 npm audit 结果为 0 |
| **平台自身安全** | **明显好于同类项目**。认证、SSRF、路径处理、加密存储、沙箱网络隔离都设计得很认真，配有大量安全回归测试 |
| **对你最大的实际风险** | **不是被黑，而是默认配置**：① Turbo 自动批准默认开启，加上域名后缀匹配，可能在你不知情时测了越界资产；② 默认没有任何时间或预算上限；③ 用订阅 OAuth 跑自动化渗透的账号风险 |
| **代码质量** | 中上。测试代码多于源码（228k 对 206k 行），CI 跑 `-race` 和 govulncheck；但存在 panic 不隔离、数据库调用无超时、个别数据竞争、超大文件和超长函数等问题 |

**一句话**：可以用，但必须**从源码本地构建**，并在第一次跑任务前检查第 3 节列出的设置。

---

## 2. 发现清单（按对你的实际风险排序）

严重度按漏洞赏金本地使用场景评估。「上游」表示问题来自 BaaRai/ARTEX，「fork」表示由 cos7 的 fork 引入。

### High

#### H1. Turbo（自动批准）默认开启，与注释和 UI 说法相反（上游，已复核）
- **代码位置**
  - `server/server.go:2145`：`Turbo: req.Turbo == nil || *req.Turbo`，不传参数就是开启。
  - `server/orchestration.go:355`：agent 通过 `spawn_task` 创建的子任务也是 `turbo := true`。
  - 这是上游提交 `782f13fd`（BaaRai，2026-12-12）"enable task-level Turbo mode by default" 改的。
  - 但 `server/dto.go:77` 和 `db/schema.sql:586` 的注释、以及 UI tooltip 仍然写着"默认关闭"。
- **Turbo 做什么**：自动通过 target gate 和"需询问"类拦截规则的审批，并把批准的主机写进 `task_scope`，进而放开沙箱出网。
- **为什么危险**：
  - 域名授权是**后缀匹配**（`db/turbo.go:408`：`d == g.Value || HasSuffix(d, "."+g.Value)`）。批准了 `example.com`，`*.example.com` 全部自动放行。
  - 漏洞赏金项目里常见的排除项（`status.example.com`、第三方托管的子域、`*.example.com` 中的 out-of-scope 资产）会被**静默测试**。
  - 另外，没有关联 company 和 intercept 规则的任务，`target_gate` 默认关闭（`server.go:2056`），这时只剩沙箱出网这一层范围控制。
- **处理**：建任务时显式设置 `turbo: false`；把每个项目的排除项写成**阻止规则**（block rule），不要只靠不批准；长期来看应该把默认值改回 false，并修正注释。
- **状态**：**已修复**（`41fdc58b`、`e9579aea`）。`POST /api/tasks`、`spawn_task` 和 `POST /api/conversations` 在 `turbo` 缺省、为 null 或 false 时都是关闭，chat 会话也一样，UI 默认值与之一致。域名后缀匹配没有变，排除项仍要写成阻止规则。

#### H2. 默认没有任何运行上限，任务可能无限消耗额度（上游，已复核）
- **代码位置**
  - `db/schema.sql:561`：`timeout_seconds DEFAULT 0`；`:872`：`max_turns DEFAULT 0`，即不限。
  - `agent/budget.go`：token、轮数、花费预算都要设置 `ARTEX_TASK_BUDGET_*` 或 `ARTEX_INTENT_BUDGET_*` 才生效（`.env.example:267-275` 默认全部注释掉）。
  - planner 没有调用 `SetRunTimeout`（`server/task_llm.go:929`），单轮 planner 既没有时间上限也没有轮数上限。
- **后果**：一个"找漏洞"类的目标永远不会被判定为完成。planner 至少每 600 秒醒一次并派发 worker，循环不会结束，持续消耗你的 Claude 订阅窗口（fork 会在 90% 时暂停等待重置，然后**继续跑**），对目标的请求也会一直持续。
- **处理**：每个任务都设 `timeout_seconds`；在 `.env` 里设置 `ARTEX_TASK_BUDGET_TOKENS`、`_TURNS`，给 planner agent 设 `max_turns`。
- **状态**：**已修复**。`.env.example` 现在自带运行预算：每个任务 2000 次 LLM 调用、1.5 亿 token，每次 worker 运行 150 次、1500 万 token（`dacd1d72`）；planner agent 的 `run_seconds`（默认 1200 秒）现在限制每一轮 planner（`cecddd12`）。第二轮新增 `ARTEX_DEFAULT_TASK_TIMEOUT_SECONDS`（`.env.example` 中为 4 小时）：没有指定超时的任务都会得到这个截止时间；操作者仍可明确要求不设截止时间，agent 不行（`0967ba6d`）。已有的 `.env` 不会自动加上这些值。

#### H3. 用订阅 OAuth 跑自动化渗透的账号和合规风险（fork 设计层面，不是代码缺陷）
- fork 自己的文档（[bridge 指南](../claude-oauth/index.zh.md)、README）已经提示：Anthropic 的条款要求 Agent SDK 开发者使用 API key，并限制通过订阅凭据转发请求。
- 另外，`agent/claude_bridge_refusal.go:23` 会在 Claude 安全机制拒绝某一轮时，**自动换到 `claude-opus-5` 重跑**这一轮。sidecar 关掉了 CLI 自带的回退，改由宿主端自己做。
- 大量自动化攻击性流量，加上系统性地绕过拒绝重试，可能导致订阅账号被标记或封禁。
- **处理**：自己读一遍条款后再决定；对恶意目标的正式工作考虑改用 API key profile；考虑禁用拒绝回退。
- **状态**：**部分修复**。拒答回退改为可选（`ARTEX_CLAUDE_REFUSAL_FALLBACK`，默认关闭）；关闭时，被拒的回合直接返回错误，任务路由的重试和 worker 的 `model_error` 重跑都不会再发一次（`d2c87ecc`、`6c8a5657`）。用订阅跑自动化流量的条款风险本身仍然存在，需要你自己判断。

### Medium

#### M1. 面板进程内工具的出网策略缺少硬性禁止列表（上游，已复核）
- **代码位置**：`agent/sandbox.go:434` 用 `sandbox.NewEgressPolicy(...)` 构建策略，但从没设置策略的 `Never` 列表（构造函数最后一个参数是 logger）。`server/server.go:2684-2712` 的 `taskScopeAdd` 接受任意 CIDR。
- **和 runner 侧的差别**：runner 侧的 egress proxy 有 `sandbox/never.go` 硬性禁止 loopback、169.254/16、Docker 子网、网关、NAT64；**在面板进程内执行的工具**（WebFetch、自定义 `http` 工具、`target_fingerprint`、共享浏览器导航）没有这层禁止。
- **攻击路径**：
  1. 你批准了很宽的 CIDR，比如内网项目里的 `10.0.0.0/8` 或 `172.16.0.0/12`，或者误填了 `0.0.0.0/0`。
  2. 被注入的 agent 用 WebFetch 访问 `127.0.0.1:8788`（无认证的录制代理，见 L1），进而访问任意地址，或者直接打 `127.0.0.1:8787` 面板 API、Postgres、runner、云上的 metadata 服务。
  3. [沙箱](sandbox.md)文档里"没有任何 scope 能打开 loopback"的说法只对 runner 侧成立。
- **处理**：永远不要把 loopback、link-local、172.16/12 这类覆盖 Docker 网段的大 CIDR 加进 scope。代码层面应该把 `neverCIDRs` 也加到 `SandboxEgressPolicy` 里，并在添加 scope 时拒绝这些前缀。
- **状态**：**已修复**（`75a5d5c7`、`98bd217e`）。面板侧工具现在有硬性禁止列表：无论 scope 怎么写，都拒绝 loopback、`0.0.0.0/8`、link-local 和 metadata 地址、NAT64 / 6to4 / Teredo 形式，以及面板自己接口所在的网络。task 和 company 的 scope 接口对宽于 `/8`（IPv4）或 `/16`（IPv6）、或与禁止列表重叠的前缀返回 `400`。第二轮把面板自身的网关、Docker 宿主机（`host.docker.internal` 等）和 `172.17.0.1` 也加入了禁止列表（`6fa1f110`）。遗留：面板没有接入的 Docker bridge 网络的网关。

#### M2. CONNECT 和 SOCKS 隧道不校验 SNI 和 Host，可借共享 CDN 打到越界站点（上游）
- **代码位置**：`sandbox/proxy.go:206+`。策略只检查 CONNECT 请求里的 authority，固定解析出的 IP 后就原样转发字节。
- **攻击路径**：先 `CONNECT in-scope.example:443`（解析到 Cloudflare、Akamai 等共享边缘 IP），再在隧道里发 `SNI/Host = out-of-scope.com`，CDN 会把请求路由给越界客户。CONNECT 也不限制端口。
- **为什么重要**：对漏洞赏金来说这是**项目规则和法律风险**，而且 prompt injection 可以有意触发它。
- **处理**：尽量开启流量捕获（MITM），让内层请求被重新检查；代码层面应该解析 ClientHello，校验 SNI 与 authority 一致。另外要知道：domain 类型的 scope 等于信任目标自己的 DNS 解析结果。
- **状态**：**已修复**（`800749b2`），有文档说明的限制。出网代理放行 `CONNECT` 或 SOCKS5 目标后，会读取客户端发出的第一段数据：TLS ClientHello 的 SNI 或 HTTP/1 的 `Host`。这个名字既不是目标本身、也不在 scope 内时关闭隧道（`deny_sni_mismatch` / `deny_host_mismatch`）。第二轮发现：开启捕获时，录制代理把被拦截隧道里的每个请求都直接转发，不做范围检查；TLS 里发出的绝对 `http://` URL 还会由面板直接拨号（可以访问到面板的 loopback）。现在走策略路由的隧道里每个内层请求都会按任务 scope 检查，绝对 URL 改走出网代理，worker 的隧道不再透传（`e200db26`）。详见[沙箱](sandbox.md)。domain 类型的 scope 仍然信任目标的 DNS 解析结果。

#### M3. 共享浏览器的 Chromium 以 `--no-sandbox` 运行在面板容器内（上游，可选功能，默认关闭，已复核）
- **代码位置**：`server/sharedbrowser.go:337`。功能开关是 `ARTEX_SHARED_BROWSER`，默认关闭（`sharedbrowser.go:39`）。另外 `skills/api-recon/scripts/runtime_harvest.js:97` 也用了 `--no-sandbox --ignore-certificate-errors`，但这个脚本在 worker 沙箱里跑，影响较小。
- **风险**：
  - 恶意目标页面只要有一个 Chromium n-day 渲染器漏洞，就能直接以 uid 10001 在**面板容器**里执行代码；那里能通过 TCP 访问 runner-net、Postgres 和本地 API。
  - 页面里的子资源、fetch、XHR 不经过范围检查（文档也承认这一点），可以用来对面板网络做 SSRF。
- **处理**：保持关闭。确实需要时，放到独立的一次性容器里，并让流量走任务的 egress proxy。
- **状态**：**已修复**（第三轮，`2c38ccfb`、`8c7e48b8`）。`ARTEX_SANDBOX=required` 时，共享浏览器运行在 runner 为每个任务创建的独立容器里（uid 10001、只读根文件系统、无挂载、只接入任务网络），页面的所有流量都经过任务的出网代理；通过派生的 seccomp 配置启用了 Chromium 自身的沙箱（`ARTEX_BROWSER_CHROMIUM_SANDBOX=off` 时在一次性容器里退回 `--no-sandbox`）。面板只通过 runner 转发的 DevTools 与它通信。遗留：只支持 Docker 后端；playwright-mcp 仍在面板里运行。详见[沙箱](sandbox.md)。

#### M4. CSP 不限制脚本，登录 token 存在 localStorage，有效期 7 天（上游，纵深防御，已复核）
- **代码位置**：`server/security_headers.go:25` 只设置了 `frame-ancestors 'self'; img-src 'self' data: blob:`；`web/src/lib/auth.ts:38` 把 token 写进 localStorage；`server/auth.go:38` 设定 7 天有效期。
- **现状**：两位审查者各自追踪了所有 HTML 输出点，**目前没有找到 XSS**：
  - 只有 2 处 `dangerouslySetInnerHTML`，都用的是静态数据。
  - markdown 用 `react-markdown`，没有 `rehype-raw`，会过滤 `javascript:` 链接。
  - 目标提供的 URL 都经过 `httpHref` 只允许 http/https。
- **风险**：将来任何一个 XSS（新功能或依赖漏洞）都能直接偷走 token，拿到平台完全控制权，相当于能执行命令并导出所有凭据。
- **处理**：加上 `default-src 'self'; script-src 'self' 'sha256-…'; connect-src 'self'; object-src 'none'; base-uri 'none'`。
- **状态**：**已修复**（CSP：`ea094a2b`；第三轮：`0b6cdd8b`、`e18ebcad`）。控制台会话改存在 HttpOnly、SameSite=Strict 的 cookie 里（HTTPS 下为 `__Host-` 前缀并带 Secure），脚本读不到；用 cookie 认证的写请求必须带 CSRF 头且来自同源请求；API 客户端仍可用 `Authorization: Bearer`。升级后已有的浏览器登录会被注销一次。

#### M5. runner 挂载 docker.sock，能访问它就等于拿到宿主机 root（上游，有意设计，已复核）
- **代码位置**：`docker-compose.yml:181`。
- **已有缓解**：
  - runner 的 API 很窄，请求里不能指定镜像、挂载、privileged、capability 或网络。
  - 它在 `internal` 网络上，`cap_drop ALL`，需要 bearer token。
  - compose 在 token 为空时拒绝启动。
- **注意**：`sandbox/types.go:308` 的 `CheckRunnerToken` 不检查 token 长度和熵。
- **处理**：token 必须用 `openssl rand -hex 32` 生成；条件允许的话用 rootless Docker 或 Podman。在 WSL2 上，这意味着 Docker VM 加上挂载进来的 Windows 文件都在风险范围内。
- **状态**：**部分修复**。token 长度不足 16 个字符时 `artex` 和 `artex-runner` 拒绝启动（`72d9bc3d`）。runner 持有 Docker socket 属于有意设计，未修改。

#### M6. 引擎健壮性问题（上游）
- **panic 不隔离**：`runTaskRoutine`（`server/engine.go:375`）、`startTaskEngine`、compaction、心跳这几处 goroutine 都没有 `recover`。一个空指针就会让所有任务崩溃；如果触发 panic 的是一条持久化的数据，还会进入崩溃循环。
- **数据库调用无超时**：734 处 Query/Exec 不带 context，也没有设置 `statement_timeout`、`idle_in_transaction_session_timeout`。一个卡住的 `FOR UPDATE` 或 advisory lock 就能耗尽 32 个连接，把所有任务和 API 一起卡死。
- **数据竞争**：`Task.Goal` 和 `PlanQuietMode` 的写入和读取不是在同一把锁下进行的（`server/retarget.go:34` 对比 `engine.go:1364`、`manager.go:1385`）。
- **调度器全表扫描**：每 5 秒扫一次会持续增长的表（`MetGoals`、`NewToolCallsSince`，见 `server/scheduler.go:207`），长期运行后会变慢。
- **状态**：**部分修复**。
  - panic 隔离：**已修复**（`1b4512dd`）。任务 goroutine 里的 panic 会连同调用栈记入日志，只让这个任务失败。
  - 数据竞争：**已修复**（`d8c65302`、`6c8a5657`）。目标和 quiet mode 改为在锁内读取。
  - 数据库超时：**部分修复**（`d836e68d`、`6c8a5657`）。连接池会话默认 `idle_in_transaction_session_timeout=5min`、`lock_timeout=5min`（DSN 里已设置的值优先）。没有全局 `statement_timeout`，因为归档、恢复和迁移可能运行很久；Query/Exec 仍不带 context。
  - 调度器扫描：**部分修复**（`0919d2ec`）。没有能触发的 trigger 时，不再每 5 秒加载工具调用的完整内容；`MetGoals` 的扫描没有加索引。

#### M7. bridge 一轮对话没有空闲超时（fork）
- **代码位置**：`agent/claude_bridge.go:496` 的 `sub.next(ctx)`。
- **问题**：上游 3 分钟的流空闲超时实现在 HTTP transport 里，而 claude-oauth 绕过了这个 transport。如果 CLI 挂住又不报错，worker 会一直等到任务截止时间，而默认情况下任务没有截止时间（H2）。
- **处理**：在 `turn()` 里每收到一个事件就重置一个空闲计时器，超时就放弃这个会话。
- **状态**：**已修复**（`f64df506`，bridge 协议 v5）。一轮对话在流空闲超时内（3 分钟；收到第一帧前为 5 分钟）没有收到任何事件就放弃并重试。sidecar 会转发 keep-alive ping 和 CLI 的重试通知，长时间思考和退避不会误触发超时。

#### M8. 外部核心库与预构建镜像不在审查范围内（信任边界）
- `go.mod:100`：`replace github.com/Autumn-27/norma => github.com/BaaRai/Norma v0.4.14`。agent 循环、工具调度和所有 LLM 请求都在这个库里，**本次没有审查**。它在 go.sum 里固定版本，并经 sum.golang.org 校验。
- `deploy/compose/ghcr.yml` 拉取的是 `ghcr.io/baarai/artex*:0.7.1`：
  - 这些是**上游**镜像，只按 tag 固定，没有按 digest 固定。
  - 里面**不包含** fork 的 claude-bridge，也无法和当前代码对照审计。
  - **不要用**这个文件，坚持本地构建。
- **状态**：**未修改**。这是信任边界，不是代码缺陷：Norma 库仍未审查，ghcr 镜像仍然不要用。

### Low

| # | 问题 | 位置 | 建议 | 状态 |
|---|---|---|---|---|
| L1 | 录制代理 `127.0.0.1:8788` 对没带认证的客户端同样放行，等于一个开放代理，可以借它进入 Docker 内网或用你的出口 IP 发流量（内网各服务仍各自需要凭据）（已复核） | `traffic/capture.go:369-375`，`docker-compose.yml:146` | 不需要时不发布 8788，或者要求 Proxy-Authorization | **已修复**（`30d8942d`）：没有任务凭据的客户端只能从面板容器内部接入；`ARTEX_CAPTURE_PROXY_OPEN=1` 恢复旧行为 |
| L2 | 不校验 Host 头，JSON 接口也不检查 Content-Type：恶意网页可以用 `text/plain` 的简单 POST 或 DNS rebinding 反复向本地登录接口发请求，可能把你锁在登录外面（不能偷 token） | `server/server_mgmt.go:167`，`server/login_limit.go` | 加 Host 白名单，要求 `application/json`（需要在你的环境里实测客户端 IP 是否都被归成同一个） | **已修复**（`ea094a2b`）：Host 白名单（`ARTEX_ALLOWED_HOSTS`，其它域名返回 `421`），公开认证接口只接受 JSON（否则 `415`）；Helm chart 自动传入 Ingress 域名（`56d5c6e4`） |
| L3 | `scripts/dev.sh` 让后端监听所有网卡，`next dev` 默认 `0.0.0.0`，`allowedDevOrigins: ["*.*.*.*"]`（已复核） | `scripts/dev.sh:18`，`web/next.config.mjs:17` | 不要用 scripts/dev.sh；要用就改成 127.0.0.1 | **已修复**（`3c35b592`）：开发服务器只监听 `127.0.0.1`，`allowedDevOrigins` 不再接受任意 IP |
| L4 | MITM CA 有效期 3 年、所有任务共用，EKU 还包含代码签名、S/MIME、时间戳（已复核） | `traffic/ca.go:113-149` | **绝对不要**把 `mitmproxy-ca-cert.pem` 导入系统或浏览器信任库 | **部分修复**（`8eeecda9`）：新生成的 CA 只用于服务器认证；已有 CA 保持不变（删除 `data/traffic/_ca` 重新生成），有效期和共用方式不变 |
| L5 | 导出的 Markdown 报告直接插入攻击者可影响的文本（标题、摘要），在 Typora、Obsidian 这类渲染 HTML 或远程图片的查看器里会被注入或泄露阅读行为 | `report/report.go:150,204` | 对单行字段转义或用行内代码包裹 | **部分修复**（`ec7e9801`）：标题、发现名称、目标、备注等单行字段已转义；按 Markdown 写的正文仍原样输出 |
| L6 | CSV 公式转义不完整（漏了开头的 `\n` 和全角 `＝＋`） | `report/findings.go:217-226` | 先做 NFKC 规范化再判断 | **已修复**（`ec7e9801`）：处理开头的换行、前导空白后的公式和全角 `＝＋－＠` |
| L7 | 浏览器扩展持有一个完整的管理员 token，权限包括 `debugger` 和 `<all_urls>`；`serverUrl` 允许明文 http | `extension/manifest.json`，`popup.js:17` | 用的时候只指向本地；最好改成只能上传流量的专用 token | **已修复**（`8a492252`；第三轮 `0b6cdd8b`、`a74b6784`）：新增可吊销的受限 API token（扩展用 `traffic:ingest`，另有 `read`，artex-mcp-server 用 `mcp`），只保存哈希 |
| L8 | runner 创建的容器没有日志大小限制，工作区也没有磁盘配额；Docker Desktop 的磁盘被写满会导致整个栈不可用 | `sandbox/docker.go:1513,1612` | 设置 `LogConfig` 的 max-size，给 `data/tasks` 设配额 | **部分修复**（`a16432d1`）：daemon 使用 `json-file` 或 `local` 驱动时日志轮转（10 MB × 3）；工作区仍没有磁盘配额 |
| L9 | 审批和拦截规则只是正则匹配的报警线，写成脚本、`python -c`、base64 都能绕过（文档承认） | `guard/guard.go:204-316` | 不要靠它防止破坏性操作；真正的范围控制靠出网代理 | **未修改**：设计如此，网络范围由出网代理强制执行 |
| L10 | 敏感环境变量的过滤是黑名单，`DATABASE_URL`、`*_APIKEY` 这类名字会漏过去（目前没有实际泄露） | `sandbox/validate.go:108` | 改成白名单 | **已修复**（`082c25db`；第三轮 `c8803d48`）：面板传给 worker 的环境变量改为白名单，黑名单保留为第二层 |
| L11 | 捕获流量里的 headers（Cookie、Authorization）在 SQLite 里是明文；数据目录权限是 0700 | `traffic/traffic.go:72-80` | 把 WSL 的数据目录放在加密卷上 | **部分修复**（第三轮 `9e22bc97`）：请求头和响应头加密存储（AES-256-GCM，密钥由面板密钥加密保存），凭据类请求头的值不再进入搜索索引；请求体、URL 和导出文件仍为明文 |
| L12 | `.env.example` 里默认 `POSTGRES_PASSWORD=change-me-please`（已复核） | `.env.example:18` | 改成随机值 | **已修复**（`dacd1d72`）：`.env.example` 留空，不设置就无法启动 Compose |
| L13 | `scripts/install.sh:151` 会执行 `curl get.docker.com \| sh`（需要交互确认）；`scripts/update.sh` 直接 `git pull` 不做签名校验（已复核） | | 自己装 Docker；更新前先看 diff | **未修改**：脚本没有改，[Bug bounty 安全配置](../getting-started/bug-bounty-setup.zh.md)要求不使用自动安装 Docker，更新前先审 diff |
| L14 | 不是图片形式的工具结果（例如截图的 base64）会被序列化成 JSON 文本发给模型，大量浪费额度，模型也看不到图片（fork） | `agent/claude_bridge_history.go:124-138` | 丢弃图片或改成以图片内容传递 | **已修复**（`ad3f8be7`）：非文本内容块换成简短的占位文本 |
| L15 | bridge 进程小问题（fork）：`cmd.Wait()` 和读 stderr 的 goroutine 有竞争，可能丢掉崩溃原因；事件行没有长度上限；`ensure()` 持锁最长等 30 秒；进程被 kill 后 `claude` 子进程可能成为孤儿 | `agent/claude_bridge_process.go:317-413,676` | 等 stderr 读完再 Wait；用 Setpgid 杀掉整个进程组 | **已修复**（`6cbc60fa`、`c935374a`）：sidecar 运行在独立进程组，kill 时连同 CLI 进程一起结束；事件行双向上限 64 MiB；退出时保留最后几行 stderr；sidecar 启动慢不再阻塞其它会话 |
| L16 | worker 领取任务出错时错误被吞掉：数据库故障看起来就像"没有工作可做" | `server/engine.go:2131` | 记录日志 | **已修复**（`50978817`）：领取任务时的数据库错误和调度器状态写入错误都会记入日志 |
| L17 | Auto agent 默认绑定了会修改平台的工具（`create_mcp`、`create_custom_tool` 等） | `server/orchestration.go:1205` | 不需要的话解绑 | **已修复**（`f7e3d373`）：新安装不再默认绑定这 6 个持久化工具；已有的绑定保持不变，需要时在 系统 → 工具 里绑定 |

### Info / 已验证安全的部分

- **fork 的 token 处理**：
  - 存储时用 `sealSecret` 加密，API 永远不返回（`json:"-"`），UI 只显示最后 4 位。
  - token 通过 stdin 的 JSON 传给 sidecar，**不走 argv**；只设置在 `claude` 子进程的环境变量里。
  - Go 端和 sidecar 端各有一层环境清理，会删掉 `ANTHROPIC_BASE_URL`、代理变量等，所以 token 不可能被环境变量重定向到别的主机。
  - 日志和 LLM 录制都会脱敏。
  - token 永远进不了沙箱：CLI 以 root 运行，agent 以 uid 10001 运行，读不到它的 `/proc/<pid>/environ`。
- **Claude Code 内置工具确实被禁用**（已复核；`sidecar/claude-bridge/src/session.ts:255-265`）：
  - `tools: []`，同时用 `disallowedTools` 按名字列出全部内置工具，`allowedTools` 只放行 `mcp__artex__*`。
  - `permissionMode: "dontAsk"`、`settingSources: []`、`strictMcpConfig: true`。
  - 运行时一旦出现未注册的工具名，会话会立即关闭。
  - 所有工具调用都回到 ARTEX 自己的沙箱和审批流程执行。
- **Claude Code CLI 自身的遥测**：审查时没有设置 `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`，所以 CLI 会照常向 Anthropic 发送非必要流量（只发给 Anthropic，不会发给 fork 作者）。现在 sidecar 会设置这个变量以及 `DISABLE_TELEMETRY`、`DISABLE_ERROR_REPORTING`、`DISABLE_AUTOUPDATER`（`d372499f`）。
- **遥测和通知都是可选的**：没设置 `OTEL_EXPORTER_OTLP_*` 就不会导出；不配置渠道就不会发通知；更新检查也需要手动开启。
- **认证**：
  - 路由权限默认拒绝，只有 7 个公开路由。
  - 首次设置要用 128 位 setup token，常量时间比较，写入是原子的。
  - JWT 固定 HS256，并绑定服务端会话，可以真正吊销。
  - 密码用 bcrypt，登录失败时对不存在的用户也做一次假比较以防时间侧信道。
  - 只认 Bearer 头，不读 cookie，所以没有 CSRF 问题。
  - CORS 不允许携带凭据。
- **默认只绑定 127.0.0.1**：Postgres 不对外发布，runner-net 是 internal 网络。
- **SQL 全部参数化**；文件操作统一用 `os.Root`，并防御符号链接、硬链接和 TOCTOU；zip 和 tar 解压防 zip-slip，也有大小上限。
- **防 SSRF**：在建立连接时检查目标地址（所以 DNS rebinding 也绕不过），重定向也受限制。
- **解析恶意输入**：所有解压都有 `LimitReader` 上限；wire 解析器做了边界检查；Python 服务禁用 pickle、用 `hmac.compare_digest` 比较 token。
- **沙箱 worker**：
  - 进程和权限：uid 10001，只读根文件系统，`CapDrop ALL`，no-new-privileges，默认 seccomp，限制 pids、内存和 CPU，`/tmp` 设为 noexec。
  - 网络：每个任务一个 internal 网络，没有 NET_RAW，UDP、DNS、ICMP 都出不去；出网只能走代理，默认拒绝，解析一次后固定 IP。
  - 无论 scope 怎么配，都不能访问 loopback、metadata 地址和 Docker 网段。
  - LLM key、数据库凭据、runner token 都不会进入 worker。

---

## 3. 首次运行前的必做清单

这份清单按加固后的默认值更新过。持续维护的版本见[Bug bounty 安全配置](../getting-started/bug-bounty-setup.zh.md)。

1. **只从源码本地构建**：`docker compose build artex artex-runner`，再执行 `docker compose --profile build-only build artex-worker artex-egress-proxy`。**不要**用 `deploy/compose/ghcr.yml`、`scripts/dev.sh`，也不要叠加 bench、egress 这些 overlay。
2. **改 `.env`**：
   - `POSTGRES_PASSWORD`：`.env.example` 里现在是空的，不设置 Compose 就拒绝启动。用 `openssl rand -hex 24` 生成后把值粘贴进去（Compose 不会执行 `.env` 里的 `$(...)`）。
   - `ARTEX_RUNNER_TOKEN`：用 `openssl rand -hex 32` 生成；短于 16 个字符时 `artex` 和 `artex-runner` 拒绝启动。
   - 保持 `ARTEX_BIND_ADDR=127.0.0.1`
   - 保持 `ARTEX_SANDBOX=required`、`ARTEX_LANDLOCK=enforce`
3. **限制消耗**：新的 `.env.example` 已带 `ARTEX_TASK_BUDGET_*`、`ARTEX_INTENT_BUDGET_*` 默认预算，保留它们或按需调整（旧的 `.env` 不会自动加上）。任务的 `timeout_seconds` 仍默认为 0，每个任务都要设；planner 每一轮受 `run_seconds`（默认 1200 秒）限制，可以再给 planner 设 `max_turns`。
4. **Turbo 保持关闭**：现在默认就是关闭，不要在项目任务上打开。开启 `target_gate`，并把项目的 out-of-scope 资产写成**阻止规则**。
5. **scope 只写精确域名或小 CIDR**：ARTEX 现在会拒绝宽于 `/8` 的前缀以及与 loopback、metadata、面板自身网络重叠的前缀，但仍不要加 RFC1918 大段。出网代理现在会检查隧道里的 SNI 和 `Host`（M2），开启流量捕获可以进一步覆盖它检查不到的部分。
6. **保持 `ARTEX_SHARED_BROWSER` 关闭**；不要导入 MITM CA；不要配置 OTEL、通知或 chatbridge，除非你明确希望目标数据被发出去。
7. **加固 WSL2**：在 `/etc/wsl.conf` 里设 `[interop] enabled=false`、`appendWindowsPath=false`，drvfs 挂载加 `umask=077`；如果用 mirrored 网络模式，确认 8787 和 8788 在局域网访问不到。
8. **Claude token** 只填在 Web UI 的 profile 里，不要写进 `.env`。拒答回退默认关闭，除非你想清楚了，否则保持关闭；sidecar 已自动设置 `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`。
9. **保护 `./keys`**（里面是 `secret.key`、`jwt.key`）和 `./data`（里面有捕获的凭据）；如果泄露，运行 `scripts/rotate-secrets.sh`。
10. **以后合并上游或 cos7 的更新**：先 `git fetch && git log -p HEAD..upstream/main` 审一遍，重点看 `go.mod`、`Dockerfile*`、`docker-compose*.yml`、`sidecar/`、`scripts/install.sh`、`scripts/update.sh`。

---

## 4. 代码修复

审查时建议在 fork 里做的代码改动（Turbo 默认值、面板侧禁止列表、CSP、panic 隔离和数据库超时、bridge 空闲超时、录制代理认证、Host 白名单、MITM CA 的 EKU 等）都已在 `security-hardening` 分支上完成。没有修改的几项及原因见第 2 节各条的状态。完整清单、对应提交和升级时可能注意到的行为变化见[安全加固改动](hardening-changes.zh.md)。

## 5. 未覆盖或待验证

- 外部 Norma 库（agent 主循环）后来单独做了审查，见 [Norma 审查](norma-review-2026-12.zh.md)。
- 后来已验证：完整的 Go 测试、`-race`、root 隔离测试和 govulncheck 在 CI 中通过；本地部署做过冒烟测试（启动时的隔离自检、首次设置与登录、Host 与 Content-Type 防护、CSP、录制代理拒绝外部客户端、重置密码）。`next 16.4.6`、`react-markdown 10.1.0` 的已知漏洞仍未逐一核对。
- `traffic/` 是否重新检查隧道：第二轮已核实——不会，并已修复（见 M2）。
- 没核实 L2 在 Docker 端口转发下，所有客户端是否都显示为同一个 IP。
- Kubernetes 后端、跨任务数据访问和依赖漏洞后来单独做了审查，见[补充审查](supplementary-review-2026-12.zh.md)。
