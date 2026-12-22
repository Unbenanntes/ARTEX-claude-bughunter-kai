# 2026 年 12 月补充审查

[2026 年 12 月安全审查](security-review-2026-12.zh.md)没有覆盖三块内容：
- Kubernetes 后端；
- 一个任务里的 agent 能否读取另一个任务的数据；
- 前端和文档站依赖的已知漏洞。

本页记录 2026-12-21 对这三块所做的只读审查，以及第三轮做的修复。

> [!NOTE]
> 文中的 `文件:行号` 指审查时的代码（`e0549851`）。威胁模型和主审查相同：恶意目标可以对 agent 做 prompt injection，worker 能读到的东西都可以用 `curl`、`raw_http` 或 `race_http` 发给它自己 scope 内的目标。

## 摘要

| 编号 | 严重度 | 发现 | 状态 |
|---|---|---|---|
| X1 | Medium | intent 的 `asset_ids` 绕过资产范围检查，把其他项目保存的凭据放进 worker 提示词 | **已修复**（`2e656c24`） |
| X2 | Medium | 跨任务编排工具信任模型给出的 `task_id` | **已修复**（`ee7bfacf`） |
| X3 | Low | `list_companies` 返回所有公司 | **已修复**（`532ae875`） |
| X4 | Low | 共享资产库保存凭据；Turbo 与公司范围 | **已修复 / 已写入文档**（`06b9066b`、`bf1eb43b`） |
| X5 | Low | `spawn_task` 接受任意 `source_task_ids` | **已修复**（`ee7bfacf`） |
| X7 | Low | fact、hint、能力和 finding 可以锚定任意资产 ID | **已修复**（`b5a4138a`） |
| K1 | Low（没有 NetworkPolicy 时为 Medium） | 面板侧工具不知道集群网段 | **已修复**（`7838bcd5`） |
| K2 | Low | 没有 ResourceQuota；所有任务共用一个沙箱卷 | **已修复 / 已写入文档**（`57d1e47d`） |
| K3–K6 | Info | 网段列表、Kubernetes 模式不录制流量、命名空间内明文通信、可变镜像标签 | **已写入文档**（`49ee62e9`） |
| D1 | Info | 依赖漏洞通告（`semver`、`css-what`、chart 检查工具） | 在本部署方式下无法利用 |

## Kubernetes 后端

确认安全的部分（`sandbox/kube.go`、`deploy/helm/artex`）：

- **runner 权限。** 只有命名空间级的 Role：pods、pods/exec、services 和 NetworkPolicy。不能访问 Secret、ConfigMap，没有 attach、port-forward，也没有任何集群级权限。面板和 Postgres 的 pod 不挂载 service account token。
- **准入策略。** 只放行 runner 构建的那几种 pod：
  - 名称和标签固定，只有一个容器，镜像固定，命令固定；
  - 以 uid 10001 和 `runAsNonRoot` 运行，seccomp 为 `RuntimeDefault`，去掉全部 capability，根文件系统只读，禁止提权；
  - 环境变量里没有 Secret，不允许 hostPath、secret 或 CSI 卷，资源限制不超过配置值。
- **网络。** 任务 pod 默认拒绝一切连接：worker 只能访问自己的出网代理，出网代理使用和 Docker 模式相同的 scope 与禁止列表，并额外加入集群和 API server 网段。策略没有生效时，启动直接失败，不会降级运行。
- **没有 `docker.sock` 的等价物。** 被盗的 runner token 比 Docker 模式下危害更小：它能在任务 worker 里执行命令，但不能创建特权 pod，也读不到面板的机密。

发现：

- **K1：面板侧工具不知道集群网段。** 只有 runner 拿到了 `ARTEX_KUBE_CLUSTER_CIDRS`。如果 scope 很宽（例如 `10.0.0.0/8`），被注入的 WebFetch 就能访问集群内部服务和 kubelet，至少在未启用 NetworkPolicy 时如此。**已修复：** chart 也把这个变量传给面板；面板的禁止列表和 scope 前缀防护都包含了这些网段；这个变量不会进入 agent 的 Bash。
- **K2：没有 pod 配额，所有任务共用一个卷。** 所有 worker 都写同一个沙箱卷，出网审计日志也在上面，一个任务就能把它写满。**已修复 / 已写入文档：** 新增可选的 `resourceQuota`，默认关闭；文档说明了要按任务限制磁盘，需要支持配额的存储。
- **K3–K6：已写入[沙箱](sandbox.md)文档：**
  - 隔离效果取决于操作者是否正确列出了集群网段；
  - Kubernetes 模式不录制 worker 流量，因此没有 MITM 证据，也不检查隧道内的请求（范围控制本身不变）；
  - 命名空间内到 runner 和 Postgres 的连接没有加密；
  - 镜像应该按 digest 固定。

## 跨任务数据访问

读取平台数据库的工具，大多由服务端而不是模型决定范围：

- `node_detail`、`list_findings`、`list_facts`、worker 轨迹工具、`get_intent_context` 和 `expand_digest`：只读取本任务的探索图，以及它声明的来源任务。
- `list_assets` 和 `list_untested_assets`：只读取已批准的 scope。
- `list_task_credentials`：只读取本任务的凭据。
- 所有 `traffic_*` 工具：只读取本任务的流量。

存在的缺口：

- **X1：intent 资产。** `add_intent` 只用拦截规则检查资产 ID，而没有任何规则时一律放行。worker 随后从全局资产表读取这些资产，连同 `auth` 和 `params` 一起放进开场消息。被注入的内容可以让 planner 指定其他项目的资产，再把它们的凭据发到攻击者的目标。**已修复：** `add_intent` 拒绝不在本任务已批准 scope 内的 ID；worker 和任务简报只通过带范围检查的加载函数读取 intent 资产。
- **X2：编排工具。** `get_task_graph`、`list_task_findings`、`get_task_node_detail`、任务 worker 轨迹工具、`add_task_hint` 和 `pause_task` 只检查任务是否存在。reporter 在每次 `report_finding` 时都会运行，输入里带着来自目标的证据，却能读取任意任务。**已修复：** 绑定到某个任务的运行只能访问该任务和它声明的来源任务。没有任务上下文的运行（Auto agent 和操作者的聊天）保留跨任务访问，这一点已写入文档。由触发器启动的运行（包括 Auto）只能访问触发它的任务。
- **X3：`list_companies`。** 在任务内只列出通过本任务已批准 scope 关联的公司。
- **X4：共享资产库。** 资产上保存的 `auth` 和 `params`，对所有已批准 scope 覆盖该主机的任务可见。这是设计如此，现在写进了文档，并建议改用 `save_task_credential` 保存机密。Turbo 永远不会自动批准 `company` 类型的 scope。
- **X5：`spawn_task` 来源。** 绑定到任务的调用方只能从本任务、它的来源任务，或同一已批准公司的任务继承数据。
- **X7：其他资产锚点。** `record_fact`、`add_hint`、`record_capability` 和 `report_finding` 会保存任意资产 ID。agent 不能借此读到资产内容，但外部资产会计入本任务的覆盖率、随任务归档导出，并在删除任务时成为流量清理的候选对象。**已修复：** 锚定的资产必须在本任务或其来源任务已批准的 scope 内，或由这些任务登记过。fact、hint 和能力带有其他 ID 时会被拒绝；finding 照常保存，只去掉该 ID，并在结果里说明。

## 依赖（D1）

通告数据截至 2026-12-21：

- **`web/`**（Next 16.4.6、React 19.2.7、react-markdown 10.1.0）：`npm audit` 和 OSV 只报告了 `semver` 6.3.1 和 7.8.5（GHSA-rfgr-cjwv-66j6，中危 ReDoS）。它们只是构建依赖，不在 ARTEX 提供的静态导出里，无法利用。`next` 没有报告；即使有服务端通告也不适用，因为静态文件由 Go 提供。
- **`site/`**（Astro 7.5.2、Starlight 0.43.3、Mermaid 12.4.1）：通过 `svgo` 引入的 `css-what` 7.0.0 有三条中危通告，都与解析 SVG 里的 CSS 有关。它只在构建时处理本仓库自己的 SVG，无法利用。npm 建议把 Astro 降级，请忽略。
- **Go 模块：** `govulncheck` 没有发现漏洞，标准库（Go 1.26.12）和可达代码都没有。
- **`deploy/helm/test/chartcheck`**（独立的、仅用于测试的模块）：它固定的 `golang.org/x/net`、OpenTelemetry 和 gRPC 版本共有十条通告。这个工具不随产品分发，只读取渲染后的 YAML，方便时升级它的依赖即可。
