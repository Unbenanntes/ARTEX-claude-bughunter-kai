# Bug bounty 安全配置

本页是用 ARTEX 打漏洞赏金项目或其它真实目标时的检查清单。默认配置适合靶场。真实项目有范围、排除项、速率要求和关于自动化的规则，而 ARTEX 只执行你配置了的东西。先读项目的规则；如果项目禁止自动化扫描，就不要把 ARTEX 对准它。

> [!WARNING]
> 把每个目标都当作恶意的。页面内容、响应头和工具输出都会进入模型的上下文，目标可以借此尝试操纵 agent（prompt injection）。把 agent 限制在范围内的是沙箱和出网代理，而不是模型的判断。保持它们开启。

## 1. 从本仓库安装

- 按[快速开始](quick-start.zh.md)在本地构建。不要用 `deploy/compose/ghcr.yml`、release 二进制或 `scripts/install.sh` 的自动安装 Docker：它们会拉取上游 [ARTEX](https://github.com/BaaRai/ARTEX) 的构建或执行远程脚本。
- 正式工作不要用 `scripts/dev.sh`，也不要用 `bench` / `egress` 这两个 Compose overlay。
- 在 `.env` 里生成密钥：
  - `POSTGRES_PASSWORD`：`openssl rand -hex 24`
  - `ARTEX_RUNNER_TOKEN`：`openssl rand -hex 32`
- 保持 `ARTEX_BIND_ADDR=127.0.0.1`。在使用 mirrored 网络模式的 WSL2 上，从另一台机器确认 8787 和 8788 端口访问不到。
- 保持 `ARTEX_SANDBOX=required` 和 `ARTEX_LANDLOCK=enforce`（默认值）。对真实目标永远不要用 `ARTEX_SANDBOX=off`：命令会直接在你的机器上、用你的网络运行。

## 2. 限制任务的消耗

- 保留 `.env.example` 里的运行预算（`ARTEX_TASK_BUDGET_*`、`ARTEX_INTENT_BUDGET_*`），或者设置你自己的。没有预算时，一个目标永远不会"达成"的任务会一直规划、派发 worker，直到你手动停止。
- 创建任务时给每个任务设超时。超时为 0 表示没有截止时间。
- 使用 Claude 订阅 profile 时，用量窗口到 90% 会暂停任务，窗口重置后再恢复，所以一个没有上限的任务会一次又一次地恢复运行。见 [bridge 指南](../claude-oauth/index.zh.md)。

## 3. 把项目的范围写进配置

- **只把项目列出的资产加进 scope。** 添加具体的主机名，或你获准测试的具体网段。ARTEX 里的通配域名会匹配所有子域：批准 `example.com` 也就覆盖了 `anything.example.com`。
- **把每个排除项都写成阻止规则。** 范围外的子域、第三方托管服务、状态页、支付服务商：即使更宽的域名在 scope 里，出网代理也会执行阻止规则。不批准某个主机，不等于阻止它。
- 项目任务**保持 target gate 开启**，这样 agent 想访问的新主机要等你批准。
- **保持 Turbo 关闭**（默认值）。Turbo 会自动批准请求。
- **避开私有网段**，除非项目本身就是内网测试。ARTEX 会拒绝宽于 `/8` 的前缀，以及任何与 loopback、metadata 或它自身网络重叠的前缀。
- 某个域名在 scope 里，就意味着 ARTEX 信任这个域名的 DNS 解析结果。如果范围内的名字解析到共享 CDN 地址，出网代理还会检查隧道里发出的 TLS SNI 和 HTTP `Host`，但请先读[这项检查的限制](../security/hardening-changes.zh.md#范围与审批)。

## 4. 对目标温和一些

- 设置噪声 profile（`ARTEX_NOISE_PROFILE=quiet`，或系统设置里的 **Target noise** 卡片）。它会给 ARTEX 自己发出的请求限速，开启流量捕获时也会给经代理的 Bash 工具限速；nmap 这类直接发包的扫描器不受限速。见[配置](../operations/configuration.md#noise-profile)。
- 如果项目要求表明身份，使用[扫描器 User-Agent](../guides/scanner-user-agent.md) 或自定义请求头。
- 不要亲自对范围内的系统做破坏性操作。针对"危险"命令的审批规则只是报警线，执意绕过的 agent 可以绕开它们，并不能提供保证。

## 5. 保护平台和你的凭据

- Claude token 只粘贴到 Web 界面的模型 profile 里，永远不要写进 `.env`。用订阅跑自动化之前，先读 [bridge 指南](../claude-oauth/index.zh.md)里关于账号的说明。拒答回退默认关闭；除非你另有决定，否则保持关闭。
- 保持 `ARTEX_SHARED_BROWSER` 关闭：它在面板容器里运行不带沙箱的 Chromium。
- 永远不要把 MITM CA（`data/traffic/_ca/mitmproxy-ca-cert.pem`）导入系统或浏览器的信任库。
- 除非你希望目标数据被发送出去，否则不要配置 OpenTelemetry、通知渠道和 chat bridge。
- `./keys` 存放加密密钥和会话密钥；`./data` 存放捕获的流量，包括发给目标的凭据。把它们放在加密磁盘上，加密备份；任何一个泄露时运行 `scripts/rotate-secrets.sh`。
- 在 WSL2 上，可以考虑在 `/etc/wsl.conf` 里设置 `[interop] enabled=false` 和 `appendWindowsPath=false`，这样 Linux 侧的任何东西都无法启动 Windows 程序。

## 6. 提交之前

- 逐条检查每个发现的证据：ARTEX 会把发现和捕获的流量绑定，但模型对影响的判断仍可能出错。
- 用[提交前报告审查](../../scripts/submission_review/README.md)对照项目的资格规则检查。
- 导出的 Markdown 报告包含受目标影响的文本。先在纯文本编辑器里读一遍，再粘贴到任何会渲染 HTML 的地方。

## 更新

上游 ARTEX 和本分支都更新频繁。更新之前，先读[备份与更新](../operations/backups-and-updates.md)，审查要合并的 diff（`git fetch && git log -p HEAD..origin/main`），并重新对照本页检查一遍。
