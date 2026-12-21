# ARTEX MCP Stdio Server (`artex-mcp-server`)

`cmd/artex-mcp-server` exposes a running ARTEX instance over the Model Context Protocol (MCP) JSON-RPC 2.0 stdio transport so external MCP clients and IDEs can inspect tasks, coverage, findings, egress posture, and reports, or start tasks and finding retests via ARTEX's authenticated HTTP API.

## Build

```bash
go build -trimpath -o artex-mcp-server ./cmd/artex-mcp-server
```

## Configuration

| Environment variable | Required | Description |
| --- | --- | --- |
| `ARTEX_URL` | Yes | Base `http://` or `https://` URL of the ARTEX server (for example `http://127.0.0.1:8787`). Credentials embedded in the URL are rejected. |
| `ARTEX_TOKEN` | Recommended | A scoped ARTEX API token, sent in `Authorization: Bearer <token>`. Never logged or echoed in errors. See [API token](#api-token). |

## API token

Create the token in the console under **System settings → API tokens**. It is shown once; ARTEX
stores only its SHA-256, and you can revoke it there at any time. Pick the smallest scope that
covers the tools you use:

| Scope | Allows | Tools that work |
| --- | --- | --- |
| `read` | `GET` requests to the API, except API token management and a task's stored credentials | every read-only tool |
| `mcp` | `read`, plus `POST /api/tasks` and `POST /api/exploration/findings/{id}/retests` | every tool, including `artex_create_task` and `artex_start_finding_retest` |

A request outside the scope gets `403`. An API token cannot sign in to the console, sign out,
change a password or manage API tokens. The console's own session is an HttpOnly cookie and cannot
be copied into `ARTEX_TOKEN`. A token keeps working while the user who created it is enabled;
disabling that user stops it.

## Security Boundaries

- **No approval bypass**: target-gate and command-intercept approvals remain human-only in the ARTEX Web UI and are intentionally not exposed as MCP tools; neither API token scope reaches them.
- **No redirect following**: HTTP redirects are refused so Bearer tokens cannot leak to another origin.
- **Strict ID validation**: `task_id` and `finding_id` must be positive integers before constructing API paths.
- **Bounded payloads**: JSON-RPC input lines are capped at 1 MiB and HTTP responses at 512 KiB.

## Available Tools

- Read-only: `artex_health`, `artex_list_tasks`, `artex_get_task`, `artex_list_findings`, `artex_get_task_coverage`, `artex_get_task_frontier`, `artex_get_task_egress`, `artex_get_task_report`
- Operator actions: `artex_create_task`, `artex_start_finding_retest`
