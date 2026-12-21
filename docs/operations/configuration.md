# Configuration

This page covers how ARTEX is configured: where settings come from, the database connection, LLM
providers, and the server-side knobs for budgets, pacing, loop detection and enrichment. It also
explains what stays on local disk. Every variable in `.env.example` is listed in the
[environment variable reference](../../.env.example).

## Where settings come from

- **`.env`** (copied from `.env.example`) is what Docker Compose passes to the containers. This is
  where a Compose deployment sets its database password, runner token, bind address and the
  optional knobs below.
- **`config.json`** (copied from `config.example.json`) holds the database connection and paths
  for a binary run outside Docker. Environment variables override it.
- **The database** holds runtime settings edited in the UI: LLM profiles, agent bindings,
  concurrency, notifications, web search, the noise profile card. These are not in `config.json`.

The exact resolution order for each setting (config file path, DSN, skill and key directories,
secret key, and others) is in the [Operations precedence table](index.md#2-configuration-precedence).
At startup the server logs one redacted `[config] snapshot {...}` line with the effective values.

## Database

Set the connection in `config.json`, with `ARTEX_PG_DSN`, or with the `ARTEX_PG_*` environment
variables (see [External PostgreSQL](external-postgres.md)):

```json
{
  "database": {
    "host": "127.0.0.1", "port": 5432,
    "user": "artex", "password": "yourpass",
    "dbname": "artex", "sslmode": "disable"
  }
}
```

In `docker-compose.yml` and `deploy/compose/ghcr.yml`, `POSTGRES_PASSWORD` is passed to ARTEX as
its own variable. The server percent-encodes it into the connection URL, so a password may contain
`/`, `?`, `%`, `@`, `:` or spaces. In `.env`, quote a value that contains `#`, and write `$$` for a
literal `$`. The `ARTEX_PG_*` variables take the password raw; quote it in a shell.

## LLM providers

`export ANTHROPIC_API_KEY=sk-...` (or `OPENAI_API_KEY`), or configure it in the UI's
"LLM Configuration" page, which can also add a local Ollama server as a keyless provider (format
"Ollama", default base URL `http://127.0.0.1:11434/v1`). Optional:
`ARTEX_LLM_PROVIDER` (`anthropic | openai | openai-responses | ollama | bedrock-gateway`), `ARTEX_LLM_MODEL`,
`ARTEX_LLM_BASE_URL`, `ARTEX_LLM_PROXY`. The model list and the connection test only reach public
addresses; to test a local server, add its exact `host:port` to `ARTEX_LLM_PRIVATE_ENDPOINTS`
(comma-separated, for example `host.docker.internal:11434`). On a self-hosted model, see
[Local models](local-models.md) for the four settings that decide whether a task can finish by proof.

> [!NOTE]
> **Claude subscription (`claude-oauth`, this fork)**
> A `claude-oauth` profile can only be created in the UI (**LLM → Model profiles → Create**, format
> **Claude OAuth**). There is no environment-variable equivalent: `ARTEX_LLM_PROVIDER` does not
> accept it, and a `CLAUDE_CODE_OAUTH_TOKEN` variable is ignored and scrubbed from the environment
> at startup. Paste the `claude setup-token` value into the profile instead. See the
> [Claude subscription bridge](../claude-oauth/index.md).

### Base URL gotcha

For the Anthropic format, enter the host **without** `/v1` (for example
`https://api.anthropic.com`); ARTEX appends `/v1/messages`. OpenAI-format providers append
`/chat/completions` (or `/responses` for `openai-responses`), so their base **does** end in `/v1`
(for example `https://api.openai.com/v1`).

### Responses extra arguments

For an **OpenAI (Responses API)** profile, enter a JSON
object in **Extra arguments (JSON)** to add top-level fields to each request. ARTEX rejects
fields it already controls, including `store` and `prompt_cache_key`. For example, an
approved [Daybreak Blue](https://developers.openai.com/api/docs/guides/daybreak) project
using `gpt-5.6-sol` can enter `{"access_programs":{"cyber":"daybreak_blue"}}`.
Choose the model and access-program value from the linked guide; the UI does not infer a
program from a model name. Test the connection before using the profile.

### OpenAI-compatible gateways

Any provider that serves an OpenAI-style
`/v1/chat/completions` endpoint works through the **OpenAI** format — no dedicated format
needed. Create a profile with format **OpenAI**, set **Base URL** to the gateway's `/v1`
root, paste the key, then click the **↻** button next to *Model* to load the provider's
catalog (`GET /v1/models`) and pick a model; models the provider adds later appear on the
next refresh. For example, a gateway at `https://api.example.com/v1` uses an API key from its
console.

### Bedrock gateway

Select **Bedrock gateway** in System → LLM for a gateway that
exposes the Bedrock `InvokeModel` and `InvokeModelWithResponseStream` paths and accepts
bearer-token authentication. Enter the gateway's base URL (for example,
`https://gateway.example.com/bedrock`), the full Bedrock model ID, and the token
in **Bearer token**. If required, enter static headers as one `Name: Value` per line
in **Custom gateway headers**. ARTEX adds `/model/{model}/invoke` (or
`/invoke-with-response-stream`), sends `anthropic_version: bedrock-2023-05-31`,
and decodes Bedrock's binary event stream. InvokeModel may return either an
Anthropic message or an OpenAI chat completion (`choices[].message.content`,
with reasoning in `message.reasoning`); ARTEX adapts the chat completion into
the same message shape, including when it arrives as `chat.completion.chunk`
frames. If the gateway rejects the Anthropic request body with HTTP 400, ARTEX
retries once with an OpenAI chat-completion body and keeps that format for later
requests. Enter the model ID manually; this
gateway format does not have a model-list operation. The token and custom header
values are encrypted in the database and are write-only in the UI. Editing the
gateway URL requires re-entering the token, so saved credentials cannot be sent
to a different host by changing the URL. This format is for bearer-authenticated
gateways; direct AWS Bedrock with SigV4 credentials is not supported.

For environment-based setup, set `ARTEX_LLM_PROVIDER=bedrock-gateway`,
`ARTEX_LLM_BASE_URL`, `ARTEX_LLM_MODEL`, and `ARTEX_LLM_API_KEY`. Optional
`ARTEX_LLM_CUSTOM_HEADERS` uses the same newline-separated `Name: Value` format.

## Tasks and agents

### Concurrency

Work agents per task, in "System Settings" (default 3). To spread them across providers, see
[Multi-provider workers](../getting-started/features.md#multi-provider-workers).

### Untrusted-output boundary

On by default. Tool results for the worker, planner, chat and main
agent are framed between nonce-tagged markers so the model treats them as data, not instructions.
Unset or empty, the boundary is on; set `ARTEX_UNTRUSTED_BOUNDARY=0` (or `false` / `off` / `no`) to
disable it. Cost: about 154 bytes per tool result plus one system note.

### Polling and failure loops

A worker that repeats the same read-only Bash or WebFetch call, with
a sleep between the calls, and gets the same response pauses for operator input. The same guard
covers `ExecuteExtraTool` (every deferred custom tool and every MCP tool) and a direct `mcp__…`
call. The signature is the tool name plus a canonical JSON fingerprint of its parameters, so key
order and whitespace do not hide a repeat, and a wrapped Bash or WebFetch call keeps that tool's
existing rule. By default, a changed response starts a new streak, even for browser reads.
Automatic classification uses only the tool part of `mcp__<server>__<tool>` to recognize
waits and writes. An extra `__` makes the boundary ambiguous and resets the streak.
Writes (such as `click`, `type`, `fill`, `submit`, or an HTTP
`POST` / `PUT` / `PATCH` / `DELETE`) break the streak. `SearchExtraTools`, `ask_operator`,
`record_fact`, and the other platform tools keep resetting it. Three repeats is the default
(`ARTEX_ANTIPOLL_REPEAT`, integer 2–100; unset or invalid stays 3).
Set `ARTEX_ANTIPOLL_EXTRA_RESPONSE_HASH=0` (or `false` / `off` / `no`) to count extra-tool reads
by call signature alone. Otherwise, the responses must match.
`ARTEX_ANTIPOLL_EXTRA_TOOLS` is a comma-separated list of additional exact tool names or prefixes
ending in `*` (`browser_*`) for tools that run outside `ExecuteExtraTool` and `mcp__…`.
To override automatic classification, list full tool names separated by commas. These lists are
empty by default, ignore case and do not accept wildcards. Use the same name for a direct call
and for the tool inside `ExecuteExtraTool`. No separate `ARTEX_ANTIPOLL_EXTRA_TOOLS` entry is needed.

```dotenv
ARTEX_ANTIPOLL_READ_TOOLS=mcp__foo__get_status
ARTEX_ANTIPOLL_WAIT_TOOLS=mcp__foo__wait
ARTEX_ANTIPOLL_MUTATE_TOOLS=mcp__foo__custom_action
```

A read uses the normal response check. A wait acts like `Sleep`: its result, even `OK` or an empty
string, does not replace the previous read. A write resets the streak. If a name appears in several
lists, a write takes priority over a wait, and a wait over a read. The fixed rules for `Bash`,
`WebFetch`, `Sleep` and reserved names such as `record_fact` and `knowledge_lookup` still apply.

A separate failure loop pauses the worker after the same
call fails with the same error three times (`ARTEX_FAILLOOP_REPEAT`, same default and range), and
an `ExecuteExtraTool` or MCP failure is counted under the inner tool name. Neither knob changes
Bash or WebFetch matching.

### Default task deadline

`ARTEX_DEFAULT_TASK_TIMEOUT_SECONDS` (`.env.example`: 14400, 4 hours; unset or `0` = none) is
the deadline of a task created without one: `timeout_seconds` omitted or `0` in
`POST /api/tasks`, an empty timeout field in the console, or an agent's `spawn_task`. When it
expires the task winds down like any timed-out task. An operator who wants one task without a
deadline enters `0` in the console's timeout field, which sends `timeout_seconds: -1`; a negative
value from `spawn_task` takes the default instead, so an agent cannot lift it. The default is
applied at creation and does not change existing tasks; a running task's deadline can be
extended or removed from the console.

### Run budgets

Off by default. `ARTEX_TASK_BUDGET_TOKENS` / `ARTEX_TASK_BUDGET_TURNS` cap a
task's total spend (planner rounds and workers); `ARTEX_INTENT_BUDGET_TOKENS` /
`ARTEX_INTENT_BUDGET_TURNS` cap one worker run. Unset or `0` means unlimited. A worker is not
started when the remaining task budget cannot cover its estimated cost (the average of finished
workers, else 50,000 tokens and 10 turns). Near the wrap-up reserve (the larger of 5% and 20,000
tokens, and 2 turns) the task enters a forced wrap-up: the planner writes a summary and final goal
judgment, and workers may only write back. The task then ends `done` if its goals are met, else
`timeout`. A normal planner round is only started when the remaining budget covers the planner
estimate and the next worker's; once spend exceeds the task budget plus the reserve, the final
planner round is skipped and the task settles without a final goal judgment (`timeout`).
Practical floor: below 50,000 tokens no worker starts; 50,000-70,000 typically gives one
worker then wrap-up; pick well above 70,000 for real exploration. Planner, worker, judge, and
compactor rows in `llm_usage` are counted back into the cap when a ledger is created, including
after a restart and after a revived run drops its ledger. A restored task already inside the
wrap-up reserve does not get another worker: only that reserve remains, and the run wraps up.
Automatic revival from agent tools (`set_goals`, `add_intent`) refuses timed-out, settling and
budget-exhausted tasks; an operator resume from the console or the chat still works while no run
budget is exhausted.
Chat, goal decomposition, and side questions are stored on the same task and are not counted.
The per-worker average is not restored (usage rows have no run boundary), so the estimate starts
from the defaults until a worker finishes in this process.

## Target traffic

### Noise profile

Off by default. `ARTEX_NOISE_PROFILE` paces the requests ARTEX sends to targets
(WebFetch, HTTP custom tools, the enrich probe). Unset or `off` keeps today's behaviour: no limit,
no cache. `quiet` = 2 req/s per host (burst 4, 1 in flight), `balanced` = 5 req/s (burst 10, 2 in
flight), `aggressive` = 20 req/s (burst 40, 4 in flight). A profile adds jitter, backs off on
429/503 (honours `Retry-After`, bounded retries, GET/HEAD/OPTIONS only), deduplicates identical
in-flight GETs and caches them briefly (60/30/10 s; never POST/PUT/PATCH/DELETE), and logs a
per-host noise line each minute. `ARTEX_TARGET_USER_AGENT` sets a User-Agent on target requests
that carry none. With traffic capture on, Bash commands that use the proxy (curl, wget,
python-requests) are paced too, per host by the same rate and jitter, and counted in the same
per-host lines. The in-flight caps, retries and cache apply only to ARTEX's own requests. This is
best effort, not a security boundary. Raw scanners such as nmap are not paced, and neither is a
command that bypasses the proxy (`--noproxy`, a removed proxy variable). With capture off,
nothing launched from Bash is paced. The low-and-slow prompt block supplies the rate flags in
every case.
The **Target noise** card in System settings sets the profile at runtime (no restart) and shows the
per-host counters; once saved, that setting takes precedence over `ARTEX_NOISE_PROFILE`.

### Low-and-slow agent guidance

Off by default. When a noise profile is set, the planner, worker,
main agent and chat agents receive a code-owned prompt block with the profile's per-host limits and
exact rate/delay flags for the installed scanners. It tells them to test one host at a time, back
off on 429/503 and never raise the rate to meet a deadline.

### Scanner User-Agent

Opt-in per task. Adds a stable ARTEX User-Agent to supported
target requests so defenders can correlate them with an approved assessment. See the
[configuration and WAF triage guide](../guides/scanner-user-agent.md).

### DNS enrichment egress

The async enrichment engine has its own boundary: it queries DNS directly, not
through the recording proxy, so a configured HTTP proxy neither carries nor hides those lookups.
`ARTEX_DNS_RESOLVERS` selects the resolvers: unset uses the deployment's `/etc/resolv.conf`,
`off` disables DNS enrichment, and a comma-separated list of `IP`, `IP:port` or `host:port`
entries restricts it to those resolvers. Without a usable resolver, enrichment stays disabled
instead of falling back to a public resolver.

## Optional services

### Task archive storage

Local disk by default. Set `ARTEX_ARCHIVE_STORAGE=s3` to
store cold task packages in an S3-compatible bucket and release their local
package space after verification. Existing local archives remain usable. See
[Task archive storage](task-archive-storage.md) for configuration, permissions,
integrity checks, temporary disk requirements and recovery.

### World model sidecar

Off by default. `ARTEX_JEPA_MODE` (`off | shadow | active`) lets the
panel ask the optional `artex-jepa` sidecar to score the traffic a task's recording proxy captured,
from secret-free structural descriptions. It never widens scope or forbids a request, and a slow or
dead sidecar never blocks a task. The model starts untrained: record transitions with
`ARTEX_JEPA_RECORD=true` and train it first, or download a published checkpoint. Start it with
the `deploy/compose/jepa.yml` overlay (or `jepa.enabled` in Helm); see [World model](../guides/world-model.md).

## Common flags

`./start.sh -addr :8787 -proxy :8788` in a release archive, or `scripts/start.sh` with the same
flags in a source checkout (`-addr` frontend/API, `-proxy` traffic recording proxy).

## Local disk usage (`data/`)

Moving PostgreSQL to an external host does **not** move the runtime `data/` directory off local
disk. `data/` still stores spilled HTTP/TCP traffic blobs (`data/traffic/_blobs`), LLM
transcripts, task working files, and local task archives, so heavy workloads can still fill the
host disk if `data/` is on a small volume. Mount `data/` on a suitably sized volume, and consider
setting `ARTEX_ARCHIVE_STORAGE=s3` (see [Task archive storage](task-archive-storage.md)) to
offload cold task archives to object storage.

On the [Docker Desktop overlay](../getting-started/install.md#3-build-and-start-on-docker-desktop-windows-and-macos),
`data/` and `keys/` are Docker named volumes rather than host directories; see
[Backups](backups-and-updates.md#backups) for how to copy them out.
