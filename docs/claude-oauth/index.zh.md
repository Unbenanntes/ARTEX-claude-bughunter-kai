# 用 Claude 订阅运行 ARTEX（`claude-oauth`）

Claude 订阅桥接由 [cos7](https://github.com/cos7) 在
[cos7/ARTEX-claude-bughunter](https://github.com/cos7/ARTEX-claude-bughunter) 中设计并实现，基于
[ARTEX](https://github.com/BaaRai/ARTEX)。本分支除[安全加固改动](../security/hardening-changes.zh.md#claude-订阅桥接)外原样沿用。

`claude-oauth` 这种 LLM 格式让 ARTEX 的 planner、worker、主 agent、chat 和各种辅助调用都跑在个人 Claude 订阅令牌（`claude setup-token`）上，而不是按 token 计费的 API Key。底层是 ARTEX 与一个轻量的 Node.js sidecar（`sidecar/claude-bridge`）通信，sidecar 驱动 [Claude Agent SDK](https://code.claude.com/docs/en/agent-sdk/overview) 和未经修改的 Claude Code CLI 二进制。模型层之上的一切——工具执行、容器沙箱、范围约束、审批关卡、目标、预算、上下文压缩——和其它 LLM 格式完全一样。

> **使用订阅认证前，请先读 Anthropic 的条款。** Anthropic 的文档说明：订阅（OAuth）登录是为 Claude Code 及其它 Anthropic 原生应用的日常使用设计的；基于 Agent SDK 开发的开发者应使用 API Key；第三方不得提供 Claude.ai 登录，也不得代表其用户通过订阅凭据转发请求。文档没有说明"一个操作者在自托管软件里通过 Agent SDK 使用自己的订阅"是否允许。决定之前请阅读 Anthropic 的[法律与合规文档](https://code.claude.com/docs/en/legal-and-compliance)和你所属订阅的条款；Anthropic 可能不经事先通知就执行这些限制。拿不准就改用常规的 API Key profile。

---

## 配置

### 1. 生成订阅令牌

在任意一台有浏览器的机器上运行 `claude setup-token`，复制打印出来的 OAuth 令牌（`sk-ant-oat01-...`）。

ARTEX 对订阅令牌做了严格的凭据隔离：

- **只存在界面里**：令牌只保存在数据库中加密的 LLM profile 里。没有服务器级的令牌设置，也没有通过环境变量配置的路径。token 为空的 profile 在启动 sidecar 之前就直接报 `no usable Claude token (401)`。
- **不继承宿主机登录**：ARTEX 从不读取宿主机或容器文件系统里已有的 `claude` 登录。
- **清理环境变量**：ARTEX 服务启动环境里的 `CLAUDE_CODE_OAUTH_TOKEN` 会被忽略，并和其它启动密钥一起被剥掉，agent 的 shell、自定义工具和 MCP 服务器都继承不到。
- **CLI 隔离**：sidecar 不继承任何令牌：看起来像密钥的变量都从它的环境里去掉，每个会话的令牌通过 stdio 放在 `open` 命令里传过去。每个 Claude Code CLI 都使用一个私有的空配置目录（`0700`，每个 sidecar 进程一个，sidecar 退出时删除），以及自己的空临时工作目录（会话关闭时删除）。

### 2. 构建或确认 sidecar

- **Docker 部署**：官方 `Dockerfile` 会自动编译 sidecar 并装到 `/app/claude-bridge`，同时装好对应平台的 Claude Code 二进制。
- **源码构建**：用 Node.js 22 或更新版本把 TypeScript sidecar 编译一次：

  ```bash
  cd sidecar/claude-bridge
  npm ci
  npm run build
  ```

  运行时，ARTEX 先在 `artex` 二进制旁边找 `claude-bridge/`、`sidecar/claude-bridge/` 或 `../sidecar/claude-bridge/`，再在当前工作目录下找 `sidecar/claude-bridge/` 或 `../sidecar/claude-bridge/`，然后用 `PATH` 里的 `node` 启动 `dist/main.js`。

### 3. 创建并绑定 profile

1. 在侧边栏（AI & Tools）打开 **LLM**，进入 **Model profiles → Create**，Format 选 **Claude OAuth**。
2. 把令牌粘贴到 `CLAUDE_CODE_OAUTH_TOKEN`。这个字段只写不读；编辑已有 profile 时留空会保留已保存的令牌——除非你改了代理，改代理需要重新输入令牌。
3. 选择模型和推理强度：
   - **默认值**：模型默认 `opus`（CLI 里指向最新 Opus 的别名），所有绑定角色的推理强度默认 `high`。两者都可以改：模型可以填具体的模型 ID 或 CLI 别名（`sonnet`、`haiku`），强度可选任何支持的级别（`low`、`medium`、`high`、`xhigh`、`max`）。
   - **模型列表**：模型选择器会查询 Anthropic Models API（`GET /v1/models`，配了代理就走 profile 的代理）；请求失败或返回为空时，退回 Claude Code 内置的 `/model` 列表。
   - **Thinking**：选 *Enabled* 时使用自适应 thinking 并显示摘要；*Disabled* 关闭 thinking。
4. 点 **Test connection** 做一次真实推理检查，然后在 profile 卡片上点 **Set as active**（新建的 profile 不会自动激活），或者把它绑定到特定 agent 或任务的 profile 链。

### 4. profile 固定与运行时默认值

订阅 profile 是**固定的（pinned）**：分给 `claude-oauth` profile 的工作永远不会切到其它 profile——全局故障转移池、任务 profile 链、熔断器都不行。即使 profile 链里它后面还排着按 token 计费的 API profile，`claude-oauth` profile 也是这条链的终点。额度快用完时，任务会干净地暂停，等窗口重置，而不是去花 API 的钱。

固定的运行参数：

- **会话生命周期**：空闲的 SDK 会话 30 分钟后关闭。sidecar 进程在 30 分钟没有活动会话或调用后自动停止。
- **并发上限**：每个 sidecar 最多保留 16 个活着的 CLI 会话。再开一个时，会淘汰最久未使用的空闲会话；忙碌的会话从不淘汰，所以数量可能短暂超过 16。
- **额度停止阈值**：任何一个起限制作用的用量窗口（5 小时、每周或按模型的窗口）达到 90% 时，新的回合会暂停。
- **拒答回退**：被模型 safeguard 拦下的回合，会把这段对话切到 `claude-opus-5`。
- **代理**：profile 代理必须是 `http://` 或 `https://`；它作为该会话 CLI 进程的 `HTTP(S)_PROXY`，模型列表请求也走它。继承来的 `HTTP_PROXY`、`HTTPS_PROXY`、`ALL_PROXY` 和 `NO_PROXY` 一律忽略。

> **省着用订阅额度**：所有角色都用 `opus` + `high`，5 小时和每周窗口消耗最快。并行 worker 很多时，可以把 worker agent（或任务的 profile 链）绑到第二个配置成 `sonnet` 的 `claude-oauth` profile 上，planner 和主 agent 留在 `opus`。

---

## 额度耗尽、挂起与自动恢复

每当某个窗口的状态变化，Claude Code 都会发出一个限流状态事件，说明当前起限制作用的窗口（5 小时、7 天，或按模型的每周窗口）是正常、超过了警告线还是已经用完，并附带重置时间和超额状态。

出现下面任一情况时，ARTEX 会对这个令牌加一个**凭据级挂起**（用其它 OAuth 令牌的 profile 照常运行）：

1. **窗口用完**：起限制作用的窗口报告状态 `rejected`，或某个回合以 `quota_exhausted` 失败。
2. **达到 90% 阈值**：窗口报告的 `utilization` 和 `surpassed_threshold` 取较大者达到 `0.90`。不带数值用量的单纯警告事件会被忽略，因为服务器端的警告阈值没有文档，可能在每周窗口还远没用完时就触发。
3. **检测到付费额外用量**：响应表明付费超额计费已经生效（`is_using_overage`、`overage_in_use`，或 `rate_limit_type == "overage"`）。

挂起生效后，正在流式输出的回合会正常结束。之后这个令牌上的模型调用直接在 ARTEX 内部被拒，不会去连 sidecar 或 Anthropic API。挂起一直持续到 `resets_at + 1 分钟`（如果没有给出重置时间，或者重置时间已经过去，就挂 30 分钟，之后的下一次调用充当探测）。多个挂起重叠时以较晚的为准，所以 5 小时窗口的重置不会解除每周窗口的挂起。

### 挂起期间任务的行为

额度挂起相当于一个干净的检查点，而不是执行错误：

- **Worker** 在回合之间的边界停下。进行中的 intent 转为 *blocked*，原因是 `llm_quota_exhausted`，完整的对话记录和已完成的工具输出都保留。任务等待期间，worker 不会领取排队中的 intent。
- **Planner** 暂停规划轮次，被拒的那次调用不记为规划重试失败。
- 新提交任务的**目标分解**会推迟而不是失败，挂起解除后自动运行。
- **主 agent 和 chat** 立即返回一条写明重置时间的错误信息。发给主 agent 的消息会留在对话历史里，重置后会和下一条消息一起被回答；chat 消息可以在窗口重新开放后重发。
- **任务超时**在等待期间暂停计时，等待的时长会加回任务的截止时间。

![订阅挂起与任务等待状态机](diagrams/claude-bridge-states.svg)

任务的等待状态存在 PostgreSQL（`task_llm_waits`）里，服务器重启后依然有效。等待期间，任务的 LLM 状态徽标显示 **Subscription limit · resumes `<time>`**，并在活动流里记录等待和恢复。重置时间一过，调度器会自动解除等待、重开所有 `llm_quota_exhausted` 的 intent 并恢复执行。

想提前手动恢复（比如刚升级了 Claude 订阅档位），打开任务的 LLM 设置点 **Save**：如果任务正在等待，这会解除该令牌上的挂起（用这个令牌的所有 profile 和任务都随之放开），并立即重开被阻塞的 intent。如果窗口其实还没恢复，第一次调用会重新进入等待；如果挂起是由付费额外用量触发的，手动恢复后的调用会继续使用额外用量。

普通的瞬时 HTTP 429 限流（与窗口耗尽无关）以及瞬时的 API 或本地 bridge 故障不会触发额度挂起，它们照常在同一个 profile 上做有界重试。

### 仪表盘用量面板

仪表盘上的 **Claude subscription usage** 面板显示每个活跃令牌最近一次观察到的窗口指标：使用百分比、距重置的剩余时间和观察时间。这些数据是从普通模型响应里附带的限流事件被动收集的——面板从不主动轮询 Anthropic，不消耗任何额度。

- 令牌以使用它的 `claude-oauth` profile 名称标识；原始令牌从不写进日志，也不会经 API 返回。
- 服务器启动时读数为空，第一次调用 Claude 之后面板才有数据。一个令牌一旦报告过任何内容，它的 5 小时和 7 天窗口就会一直列出（对应窗口还没有报告时显示 *No data yet*）；按模型的每周窗口和额外用量窗口在 CLI 报告后才出现。`utilization` 是 0–1 之间的比例，没有报告数值或窗口已重置时为 `null`。
- 因为 CLI 只在状态变化时发事件，不是每个回合都发，时间戳可能是几分钟前的。`resets_at` 已经过去的窗口显示为已重置。达到或超过 90% 的行会高亮，被挂起的令牌显示 **Paused until `<time>`**。

任何已登录用户都可以查询背后的接口 `GET /api/llm/claude-usage`：

```jsonc
{
  "stop": 0.9,
  "credentials": [
    {
      "credential": "token:3f9a1c0d5e7b2a64", // Derived credential key, never the OAuth token
      "profiles": ["Claude Max", "Claude planner"],
      "hold": null,                           // Or {"reason":"near_limit","window":"seven_day","until":"...","resets_at":"..."}
      "windows": [
        {
          "window": "five_hour",
          "utilization": 0.37,
          "resets_at": "2026-12-08T21:00:00Z",
          "status": "allowed",
          "reset": false,
          "using_overage": false,
          "observed_at": "2026-12-08T18:02:11Z"
        },
        {
          "window": "seven_day",
          "utilization": null,
          "resets_at": null,
          "reset": true,
          "using_overage": false,
          "observed_at": "2026-12-01T09:40:00Z"
        }
      ]
    }
  ]
}
```

---

## Safeguard 拒答回退

模型 safeguard 在回合中途叫停一个回复（`stop_reason: "refusal"`）时，ARTEX 会丢弃这个被拒的回合，而不是把它当作 assistant 回复交给上层。provider 会在同一个 profile、同一个订阅下把这段对话切到 `claude-opus-5`，profile 的其它设置（effort、thinking、工具、system prompt）保持不变，并从 ARTEX 自己的干净对话历史重建会话。回退仍走同一个订阅，计入同样的限额，包括 Opus 的每周窗口。

- **无感切换与重试切换**：如果拒答到达之前还没有任何内容块流给调用方，provider 会在 `claude-opus-5` 上重建会话，并在同一次调用里立即重试。如果已经流出了部分文本，这次调用返回一个可重试的错误，由 ARTEX 的任务路由或 worker 错误处理在 `claude-opus-5` 上重新发起这一回合。
- **会话粘性**：切换之后，这段对话会一直留在 `claude-opus-5` 上，直到它的会话空闲 30 分钟过期（或 ARTEX 服务器重启）。同一个 profile 上并发的其它对话仍使用 profile 的主模型。
- **防止循环**：如果已经在 `claude-opus-5` 上又遇到拒答，错误会直接抛出，不再换模型，也不做 profile 故障转移。
- **关闭 CLI 自带的回退**：Claude Code 内部的拒答回退和同模型拒答重试都被显式关闭（`CLAUDE_CODE_DISABLE_REFUSAL_FALLBACK=1`、`CLAUDE_CODE_DISABLE_REFUSAL_RETRY=1`、`switchModelsOnFlag: false`），CLI 不会背着 ARTEX 改动会话历史。每次回退切换都会在 `INFO` 级别打一条 `[claude-bridge] refusal fallback` 日志，带会话 key、原模型和目标模型，以及拒答类别。

---

## Bridge 的工作方式

![Bridge 层部署视图](diagrams/bridge-deployment.svg)

ARTEX 内部的 LLM 层是无状态的，每次请求都传完整的消息历史；而 Claude Agent SDK 的会话在长驻的 CLI 进程里保存状态。对每个 ARTEX 对话（planner、worker 或 chat），Go provider 把它的会话 ID 映射到 sidecar 里的一个 SDK 会话，并保存这个会话已经处理过的消息的密码学摘要：

- **增量续接**：新调用的历史等于已保存的摘要再加一条新的 user 回合（工具执行结果或新的用户文本）时，provider 发送只含增量的 `continue` 命令。这样底层的 Claude 会话和它的 prompt cache 都保持不变。
- **会话重建**：历史出现分叉时——上下文压缩、新解锁的技能工具、改过的 system prompt、任务恢复，或者 CLI 进程已关闭或失步——provider 会开一个新的 SDK 会话，并在第一条消息里以带随机分隔符（nonce）的文字记录重放之前的回合。
- **一次性调用**：不带工具的请求（压缩摘要、旁路提问、后台辅助调用）在临时会话里运行，完成后立即关闭。

ARTEX 通过一个进程内 MCP 服务器（`mcp__artex__<name>`）把自己的工具暴露给 SDK，JSON Schema 逐字节一致。Claude Code 的所有内置工具（shell、文件编辑、网页抓取等）都通过 `tools: []` 关闭，并在 `disallowedTools` 里再禁一遍。模型发出工具调用时，sidecar 把 MCP handler 挂起，并向 ARTEX 发出 `turn_done`。ARTEX 通过正常的容器沙箱和审批流程执行工具，然后在下一条 `continue` 命令里带上输出，放开挂起的 handler。

![一次工具调用回合与续接](diagrams/claude-bridge-sequence.svg)

模型调用会话不提供的工具名（比如裸的 `node_detail`）时，CLI 回一个错误，ARTEX 收到的是 `unavailable__<名字>`，自己也跑不了，会话继续。如果 CLI 自己发起了没被要求的回合，或者模型调用 Claude Code 内置工具、服务端工具或别的 MCP server 的工具，sidecar 会立即判定**失步（desync）**并结束会话，ARTEX 下次调用时从权威历史干净地重建。本地 bridge 故障（比如 sidecar 意外退出，或者在任何事件流出之前失步）会自动在新会话上重试一次。会话关闭时，ARTEX 会记录回合数、工具调用数、重建次数和 token 用量（含 cache 读写）。

更深入的架构资料：

- 协议规范：[`sidecar/claude-bridge/PROTOCOL.md`](../../sidecar/claude-bridge/PROTOCOL.md)
- Go 与 TypeScript 类结构：[`diagrams/claude-bridge-classes.svg`](diagrams/claude-bridge-classes.svg)
- 架构与设计取舍：[架构设计](design.zh.md)
- 实现笔记与状态：[实现笔记](implementation-notes.zh.md)
- 图的生成脚本：`docs/claude-oauth/diagrams/gen_bridge_diagrams.py`

---

## 与直连 API provider 的区别

- **会话重建会重置 prompt cache**：重建会话时，对话历史作为一条新的文字记录消息发送，产生一次全量 cache write。普通的多轮工具循环会让缓存保持命中；压缩、动态工具集变化和服务器重启各会触发一次重建。
- **之前的 thinking 块不会重放**：带密码学签名的 thinking 块无法注入新开的会话，所以重建后的会话只能通过可见的 assistant 文本和工具调用保留之前的推理。
- **文字记录式重放**：在重建的会话里，之前的回合以结构化文本块的形式出现在第一条 user 提示里（列出角色、文本、工具调用 ID 和参数、工具结果），而不是原生的多轮 API 消息。
- **CLI 注入的 system 上下文**：每个 Claude Code 请求都会在前面加一个简短的计费头、一行 Agent SDK 标识、一个运行环境块（指向一个空的临时目录、操作系统和日期），以及一条账号邮箱说明。SDK 没有提供去掉这些内容的选项。
- **账号额度共享**：用量限额由 planner、所有 worker、主 agent、chat，以及使用同一账号的任何交互式 Claude Code 或 `claude.ai` 会话共同消耗。
- **不生效的 profile 设置**：profile 级的自定义速率限制、自定义会话 header、自定义 `User-Agent`、`temperature`、stop sequences 和连接重试次数都不适用（CLI 自己管理 HTTP 传输和瞬时重试）。`max_output_tokens` 在开会话时生效。
- **LLM 流量录制**：token 计数和直连 API provider 完全一样。开启原始 LLM 录制时，ARTEX 记录的是与 sidecar 之间交换的、已擦除令牌的 JSON Lines 命令和事件，而不是 CLI 二进制实际发出的 HTTPS 请求体。
- **进程开销**：活跃任务会运行一个 Node.js sidecar 进程，外加每个活会话一个 Claude Code CLI 子进程（最多 16 个并发会话）。
