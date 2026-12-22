# December 2026 supplementary review

The [December 2026 security review](security-review-2026-12.md) left three areas out: the
Kubernetes backend, whether an agent in one task can read another task's data, and the known
vulnerabilities of the frontend and docs-site dependencies. This page records a read-only review of
those areas (2026-12-21) and the fixes made in round 3.

> [!NOTE]
> File and line references point at the code as reviewed (`e0549851`). The threat model is the
> same as the main review: a hostile target can prompt-inject the agent, and anything a worker can
> read it can send to its own in-scope target with `curl`, `raw_http` or `race_http`.

## Summary

| ID | Severity | Finding | Status |
|---|---|---|---|
| X1 | Medium | Intent `asset_ids` bypass asset scoping and put other programs' stored credentials into a worker prompt | **Fixed** (`2e656c24`) |
| X2 | Medium | Cross-task orchestration tools trust the `task_id` the model names | **Fixed** (`ee7bfacf`) |
| X3 | Low | `list_companies` returns every company | **Fixed** (`532ae875`) |
| X4 | Low | The shared asset library stores credentials; Turbo and company scope | **Fixed / documented** (`06b9066b`, `bf1eb43b`) |
| X5 | Low | `spawn_task` accepts any `source_task_ids` | **Fixed** (`ee7bfacf`) |
| X7 | Low | Facts, hints, capabilities and findings can be anchored to any asset ID | **Fixed** (`b5a4138a`) |
| K1 | Low (Medium without NetworkPolicy) | Panel-side tools do not know the cluster CIDRs | **Fixed** (`7838bcd5`) |
| K2 | Low | No ResourceQuota; one shared sandbox volume | **Fixed / documented** (`57d1e47d`) |
| K3–K6 | Info | CIDR lists, no capture in Kubernetes mode, plain in-namespace traffic, mutable image tags | **Documented** (`49ee62e9`) |
| D1 | Info | Dependency advisories (`semver`, `css-what`, chart-check tool) | Not exploitable in this deployment |

## Kubernetes backend

What was verified as sound (`sandbox/kube.go`, `deploy/helm/artex`):

- **Runner permissions.** A namespaced Role only: pods, pods/exec, services and NetworkPolicies.
  It has no access to Secrets, ConfigMaps, attach, port-forward or anything cluster-wide. The panel
  and Postgres pods do not mount a service-account token.
- **Admission policies.** They admit exactly the pods the runner builds:
  - fixed names and labels, one container, the pinned image and a fixed command;
  - uid 10001, `runAsNonRoot`, seccomp `RuntimeDefault`, all capabilities dropped, read-only root
    filesystem, no privilege escalation;
  - no Secrets in the environment, no hostPath, secret or CSI volumes, and resource limits within
    the configured values.
- **Network.** Task pods are default-deny: a worker can only reach its own egress proxy, and the
  proxy applies the same scope and never-list as in Docker mode, extended with the cluster and API
  server ranges. Startup fails closed if the policies are not enforced.
- **No `docker.sock` equivalent.** A stolen runner token is worth less than in Docker mode: it can
  run commands in task workers, but cannot create privileged pods or read the panel's secrets.

Findings:

- **K1 — panel-side tools did not know the cluster CIDRs.** Only the runner got
  `ARTEX_KUBE_CLUSTER_CIDRS`. With a broad scope such as `10.0.0.0/8`, a prompt-injected WebFetch
  could reach in-cluster services and kubelets, at least when NetworkPolicy enforcement is off.
  **Fixed:** the chart passes the variable to the panel too; the panel never-list and the
  scope-prefix guard include those ranges. The variable does not reach agent Bash.
- **K2 — no pod quota, one shared volume.** Every worker writes to one sandbox volume that also
  holds the egress audit logs, so one task can fill it. **Fixed / documented:** an optional
  `resourceQuota` (off by default). The docs explain that per-task disk limits need
  quota-capable storage.
- **K3–K6 — documented** in [Sandbox](sandbox.md):
  - isolation depends on the operator listing the cluster CIDRs correctly;
  - Kubernetes mode records no worker traffic, so there is no MITM evidence or inner-request check
    (scope enforcement is unchanged);
  - in-namespace connections to the runner and Postgres are unencrypted;
  - images should be pinned by digest.

## Cross-task data access

The tools that read the platform database are mostly scoped by the server, not by the model:

- `node_detail`, `list_findings`, `list_facts`, the worker-trace tools, `get_intent_context` and
  `expand_digest` read only the task's own exploration and its declared source tasks.
- `list_assets` and `list_untested_assets` read the approved scope.
- `list_task_credentials` reads only the task's own credentials.
- Every `traffic_*` tool reads only the task's own traffic.

The gaps:

- **X1 — intent assets.** `add_intent` checked asset IDs only against intercept rules, which allow
  everything when none are set. The worker then loaded those assets from the global table, `auth`
  and `params` included, into its start message. Injected text could make the planner name
  another program's assets and have their credentials sent to the attacker's target.
  **Fixed:** `add_intent` refuses IDs outside the task's approved scope, and the worker and task
  brief load intent assets only through the scoped loader.
- **X2 — orchestration tools.** `get_task_graph`, `list_task_findings`, `get_task_node_detail`, the
  task worker-trace tools, `add_task_hint` and `pause_task` only checked that the named task
  existed. The reporter (which runs on every `report_finding`, with target-derived evidence) could
  read any task. **Fixed:** a run tied to a task may only name that task and its declared sources.
  Runs with no task context — the Auto agent and operator chat — keep cross-task access, which is
  documented. A trigger-fired run, Auto included, is limited to its trigger tasks.
- **X3 — `list_companies`.** Inside a task it now lists only companies linked through the task's
  approved scope.
- **X4 — the shared asset library.** `auth` and `params` stored on an asset are visible to every
  task whose approved scope covers that host; this is by design and now documented, with
  `save_task_credential` recommended for secrets. Turbo never approves `company` scope.
- **X5 — `spawn_task` sources.** A task-bound caller may only inherit from its own task, its sources
  or a task of the same approved company.
- **X7 — other asset anchors.** `record_fact`, `add_hint`, `record_capability` and `report_finding`
  stored any asset ID. That exposed no asset content to the agent, but the foreign asset counted in
  the task's coverage, was exported with its archive, and became a candidate of the traffic cleanup
  when the task is deleted. **Fixed:** an anchor must be in the approved scope of the task or its
  sources, or recorded by one of those tasks. Facts, hints and capabilities with another ID are
  refused; a finding is saved without it and the result says so.

## Dependencies (D1)

Advisory data as of 2026-12-21:

- **`web/`** (Next 16.4.6, React 19.2.7, react-markdown 10.1.0): `npm audit` and OSV report only
  `semver` 6.3.1 and 7.8.5 (GHSA-rfgr-cjwv-66j6, moderate ReDoS). They are build-time dependencies
  that are not in the static export ARTEX serves, so they are not exploitable. Nothing is reported
  for `next`; its server-side advisories would not apply anyway, because Go serves the static files.
- **`site/`** (Astro 7.5.2, Starlight 0.43.3, Mermaid 12.4.1): `css-what` 7.0.0 through `svgo`
  (three moderate advisories about parsing CSS inside SVGs). It only runs at build time on this
  repository's own SVGs, so it is not exploitable. Ignore npm's suggestion to downgrade Astro.
- **Go module:** `govulncheck` reports no vulnerabilities, in the standard library (Go 1.26.12) or
  in reachable code.
- **`deploy/helm/test/chartcheck`** (a separate test-only module): ten advisories in
  `golang.org/x/net`, OpenTelemetry and gRPC versions it pins. The tool is not shipped and only
  reads rendered YAML; update its modules when convenient.
