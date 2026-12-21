// One host session = one long-lived Agent SDK query() in streaming-input mode.
//
// Host tools live on an in-process MCP server. When the model calls one, the
// CLI invokes our handler, which parks until the host sends the result. The
// assistant turn is reported to the host on message_stop, never on handler
// invocation: the CLI invokes handlers before message_stop, and (without
// readOnlyHint) one at a time, so the host may answer calls whose handler has
// not run yet. Those results are stored and returned the moment the handler
// fires.
//
// The host is stateless and resends history on every call; it only stays in
// step with this session if the model never runs a turn the host did not ask
// for. Anything that breaks that (a model turn while no host turn is open, a
// tool result the host did not supply, a restarted response) tears the session
// down; the host rebuilds from its own history on the next call.
//
// A reply that ends with stop_reason "refusal" is not a turn the host can
// keep: it fails as kind refusal and the session goes, and the host moves the
// conversation to its refusal fallback model. The CLI's own refusal fallback
// and refusal retry are off (env.ts), so the CLI never switches or retries by
// itself; if it says it did, that is a desync.
//
// A call to a name this session does not serve (a bare host name, a host tool
// not offered in this session) never reaches a handler: the CLI answers it with
// its own "No such tool available" error and carries on. Unless the name is a
// CLI built-in or another server's tool (a desync, as before), the call goes to
// the host as unavailable__<name> and stays in the host turn; the host's own
// answer for it is discarded. When every call of the reply was such a call, the
// CLI asks the model again at once: what it streams is held until the host's
// continue for those calls opens the next host turn, then replayed into it.

import { mkdtempSync, rmSync } from "node:fs";
import { rm } from "node:fs/promises";
import { join } from "node:path";
import type { AccountInfo, McpSdkServerConfigWithInstance, ModelInfo, Options, SDKMessage, SDKUserMessage } from "@anthropic-ai/claude-agent-sdk";
import { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js";
import { CallToolRequestSchema, ListToolsRequestSchema, type CallToolResult } from "@modelcontextprotocol/sdk/types.js";
import { oauthToken, sdkEnv } from "./env.js";
import { bridgeError, classifyAssistantError, classifyText, refusalError, scrub, type RateLimitState } from "./errors.js";
import { CLI_BUILTIN_TOOLS, isBuiltinToolName, MODEL_PREFIX, SERVER_NAME, ToolNameMap, unavailableName } from "./names.js";
import type { BridgeError, BridgeEvent, RateLimitInfo, SessionOptions, TextBlock, ToolResult } from "./protocol.js";
import { AsyncQueue, canonicalJson, sleep } from "./util.js";

/** _meta key the CLI stamps on tools/call requests. */
export const TOOL_USE_ID_META = "claudecode/toolUseId";
/** Per-server tool-call timeout: the largest value a Node timer accepts (~24.8 days). */
export const SERVER_TIMEOUT_MS = 2_147_483_647;
/** Fixed title: suppresses the CLI's separate title-generation request. */
export const SESSION_TITLE = "artex-bridge";
/**
 * Model responses the CLI may run ahead while every call of the previous one
 * was answered by the CLI itself and the host has not continued yet. Each needs
 * the model to name only unserved tools again; past this the session goes.
 */
export const MAX_HELD_RESPONSES = 4;

export interface QueryLike extends AsyncIterable<SDKMessage> {
  interrupt(): Promise<unknown>;
  close(): void;
  supportedModels(): Promise<ModelInfo[]>;
  accountInfo(): Promise<AccountInfo>;
}

export type QueryFn = (params: { prompt: AsyncIterable<SDKUserMessage>; options: Options }) => QueryLike;

export interface SessionDeps {
  queryFn: QueryFn;
  emit: (ev: BridgeEvent) => void;
  log: (msg: string, fields?: Record<string, unknown>) => void;
  baseEnv: Readonly<Record<string, string | undefined>>;
  /** Parent of the per-session empty working directories. */
  tmpRoot: string;
  /** Private CLAUDE_CONFIG_DIR shared by the CLIs of this sidecar. */
  configDir: string;
  onClosed: (s: Session) => void;
  /** How long a handler without a tool_use_id waits for its streamed block (ms). */
  correlateWaitMs?: number;
  /** Bound on the interrupt() round trip before the session is closed anyway (ms). */
  interruptWaitMs?: number;
}

type State = "active" | "idle" | "closed";

interface ToolBlock {
  id: string;
  name: string; // host name
  json: string;
}

interface CurrentMessage {
  id: string;
  stopped: boolean;
  stopReason: string | null;
  toolUseIds: string[];
  blocks: Map<number, ToolBlock>;
}

interface Parked {
  resolve: (r: CallToolResult) => void;
}

export class Session {
  private state: State = "active";
  private turn: string | undefined;
  private q: QueryLike | undefined;
  private readonly input = new AsyncQueue<SDKUserMessage>();
  private readonly names: ToolNameMap;
  private readonly cwd: string;
  private closing = false;

  private cur: CurrentMessage | undefined;
  private readonly seenMessageIds = new Set<string>();
  /** tool_use ids of the last reported assistant message, in block order, awaiting host results. */
  private expected: string[] = [];
  private readonly parked = new Map<string, Parked>();
  private readonly ready = new Map<string, CallToolResult>();
  private readonly delivered = new Set<string>();
  /** Completed tool_use blocks not yet bound to a handler call (fallback correlation). */
  private unbound: ToolBlock[] = [];
  private blockWaiters: (() => void)[] = [];
  private rateLimit: RateLimitState | undefined;
  /** User prompts pushed to the CLI and results received: each prompt starts one CLI turn that ends in one result. */
  private promptsPushed = 0;
  private resultsSeen = 0;
  /** tool_use ids the CLI answered itself (names this session does not serve). */
  private readonly cliAnswered = new Set<string>();
  /** SDK messages that arrived while only CLI-answered calls were pending, in order. */
  private held: SDKMessage[] = [];
  private heldResponses = 0;
  private holdWaiters: (() => void)[] = [];
  /** The tools the CLI reported in system/init. */
  private initTools: string[] = [];

  constructor(
    readonly id: string,
    private readonly opts: SessionOptions,
    private readonly deps: SessionDeps,
  ) {
    this.names = new ToolNameMap(opts.tools.map((t) => t.name));
    this.cwd = mkdtempSync(join(deps.tmpRoot, "artex-claude-bridge-"));
  }

  get isClosed(): boolean {
    return this.state === "closed";
  }

  // ------------------------------------------------------------ host commands

  /** Starts the SDK query with the opening user message as the first turn. */
  start(turn: string, prompt: TextBlock[]): void {
    this.turn = turn;
    this.state = "active";
    if (this.names.collisions.length > 0) {
      this.failTurn(bridgeError("bad_request", `tool names collide after MCP normalization: ${this.names.collisions.join(", ")}`));
      return;
    }
    if (prompt.length === 0) {
      this.failTurn(bridgeError("bad_request", "open needs a non-empty prompt"));
      return;
    }
    try {
      this.pushPrompt(prompt);
      this.q = this.deps.queryFn({ prompt: this.input, options: this.buildOptions() });
    } catch (e) {
      this.failTurn(classifyText(String((e as Error)?.message ?? e)));
      return;
    }
    void this.pump(this.q);
  }

  /**
   * The next host turn: tool results for the pending calls (plus any extra
   * user content, folded into the last result), or a plain user message.
   */
  continueTurn(turn: string, toolResults: ToolResult[] | undefined, prompt: TextBlock[] | undefined): void {
    if (this.state !== "idle") {
      // Not this turn's error to report on the running turn: answer on the new one.
      this.deps.emit({ type: "turn_error", session: this.id, turn, error: bridgeError("bad_request", `session is ${this.state}`) });
      if (this.state !== "closed") this.close("protocol misuse");
      return;
    }
    this.turn = turn;
    this.state = "active";
    const results = toolResults ?? [];
    const extra = (prompt ?? []).filter((b) => b.type === "text");
    if (this.expected.length > 0) {
      const want = [...this.expected].sort().join(",");
      const got = results.map((r) => r.tool_use_id).sort().join(",");
      if (want !== got) {
        this.failTurn(bridgeError("bad_request", `tool results do not match the pending calls (want ${want}, got ${got || "none"})`));
        return;
      }
      const hostAnswered = this.expected.filter((id) => !this.cliAnswered.has(id));
      const lastId = hostAnswered[hostAnswered.length - 1];
      if (lastId === undefined && extra.length > 0) {
        // The CLI answered every call itself and may already be asking the
        // model again: there is no result left to carry this content.
        this.failTurn(bridgeError("desync", "user content came with the results of calls the CLI already answered itself"));
        return;
      }
      this.expected = [];
      for (const r of results) {
        // The CLI already gave the model its own error for this call; the
        // host's answer (its own unknown-tool error) has nowhere to go.
        if (this.cliAnswered.has(r.tool_use_id)) continue;
        const content: TextBlock[] = [...(r.content ?? [])];
        // Extra user content that arrived with the results (todo reminders,
        // task notifications, skill text). The CLI has no slot for it besides
        // a tool result, and the model reads it in the same user turn either way.
        if (r.tool_use_id === lastId) content.push(...extra);
        this.settle(r.tool_use_id, { content: content.map((b) => ({ type: "text" as const, text: b.text })), ...(r.is_error ? { isError: true } : {}) });
      }
      this.drain();
      return;
    }
    if (results.length > 0) {
      this.failTurn(bridgeError("bad_request", "tool results sent but no tool call is pending"));
      return;
    }
    if (extra.length === 0) {
      this.failTurn(bridgeError("bad_request", "continue needs tool results or a prompt"));
      return;
    }
    try {
      this.pushPrompt(extra);
    } catch {
      this.failTurn(bridgeError("session_ended", "session input is closed"));
    }
  }

  private pushPrompt(blocks: TextBlock[]): void {
    this.input.push(userMessage(blocks));
    this.promptsPushed++;
  }

  /** Stops the running turn (best effort) and closes the session. */
  async interrupt(): Promise<void> {
    if (this.state === "closed") return;
    this.closing = true;
    if (this.state === "active" && this.turn !== undefined) {
      this.deps.emit({ type: "turn_error", session: this.id, turn: this.turn, error: bridgeError("interrupted", "interrupted by the host") });
      this.turn = undefined;
    }
    if (this.q) {
      await Promise.race([this.q.interrupt().catch(() => undefined), sleep(this.deps.interruptWaitMs ?? 3000)]);
    }
    this.close("interrupted");
  }

  /** Closes the session; parked handlers return an error to the CLI, which is then stopped. */
  close(reason: string): void {
    if (this.state === "closed") return;
    this.state = "closed";
    this.closing = true;
    for (const p of this.parked.values()) p.resolve({ content: [{ type: "text", text: "session closed" }], isError: true });
    this.parked.clear();
    this.ready.clear();
    this.held = [];
    for (const w of this.blockWaiters.splice(0)) w();
    for (const w of this.holdWaiters.splice(0)) w();
    this.input.end();
    try {
      this.q?.close();
    } catch {
      // already gone
    }
    try {
      rmSync(this.cwd, { recursive: true, force: true });
    } catch {
      // EBUSY on Windows while the CLI still holds it: retry in the background.
      void rm(this.cwd, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 }).catch(() => undefined);
    }
    this.deps.emit({ type: "session_closed", session: this.id, reason });
    this.deps.onClosed(this);
  }

  // ------------------------------------------------------------ SDK side

  private buildOptions(): Options {
    const o = this.opts;
    const thinking = o.thinking
      ? o.thinking.type === "enabled"
        ? { type: "enabled" as const, ...(o.thinking.budget_tokens ? { budgetTokens: o.thinking.budget_tokens } : {}), ...(o.thinking.display ? { display: o.thinking.display } : {}) }
        : o.thinking
      : undefined;
    const allowed = new Set<string>();
    for (const t of o.tools) allowed.add(this.names.modelName(t.name));
    return {
      ...(o.model ? { model: o.model } : {}),
      ...(o.system ? { systemPrompt: o.system } : {}),
      tools: [],
      // Second layer: the built-ins are also denied by name, so the session
      // stays shell-less even if the empty tool list stopped removing them.
      disallowedTools: [...CLI_BUILTIN_TOOLS],
      // A tool-less call (summaries, side questions) needs no server at all.
      ...(o.tools.length > 0 ? { mcpServers: { [SERVER_NAME]: this.buildServer() } } : {}),
      allowedTools: [...allowed],
      permissionMode: "dontAsk",
      includePartialMessages: true,
      settingSources: [],
      strictMcpConfig: true,
      persistSession: false,
      verbatimPrompts: true,
      title: SESSION_TITLE,
      // Second gate on the CLI's own refusal fallback (env.ts has the master
      // switch): the host owns model switches after a refusal.
      settings: { switchModelsOnFlag: false },
      cwd: this.cwd,
      env: sdkEnv(this.deps.baseEnv, { oauthToken: oauthToken(o.oauth_token), configDir: this.deps.configDir, proxy: o.proxy, maxOutputTokens: o.max_output_tokens }),
      ...(thinking ? { thinking } : {}),
      ...(o.effort ? { effort: o.effort } : {}),
      stderr: (s: string) => {
        const line = scrub(s);
        if (line) this.deps.log("cli stderr", { session: this.id, line });
      },
    };
  }

  private buildServer(): McpSdkServerConfigWithInstance {
    // No capabilities in the constructor: McpServer would install its own
    // Zod-based tools/list and tools/call handlers and refuse ours, and its
    // tool() helper rejects raw JSON Schema. The low-level handlers serve the
    // host schemas byte-identical.
    const mcp = new McpServer({ name: SERVER_NAME, version: "1.0.0" });
    mcp.server.registerCapabilities({ tools: {} });
    mcp.server.setRequestHandler(ListToolsRequestSchema, async () => ({
      tools: this.opts.tools.map((t) => ({
        name: t.name,
        description: t.description,
        inputSchema: (t.input_schema && typeof t.input_schema === "object" && "type" in t.input_schema
          ? t.input_schema
          : { type: "object", ...(t.input_schema ?? {}) }) as { type: "object"; [k: string]: unknown },
        // Keep every schema in the prompt rather than behind tool search.
        _meta: { "anthropic/alwaysLoad": true },
      })),
    }));
    mcp.server.setRequestHandler(CallToolRequestSchema, (req, extra) => this.onToolCall(req.params, extra));
    return { type: "sdk", name: SERVER_NAME, instance: mcp, timeout: SERVER_TIMEOUT_MS };
  }

  private async pump(q: QueryLike): Promise<void> {
    try {
      for await (const m of q) {
        if (this.state === "closed") break;
        if (this.closing) continue; // interrupt in progress: drain, report nothing
        if (this.held.length > 0 || this.holding()) this.hold(m);
        else this.onMessage(m);
      }
      if (this.state !== "closed" && !this.closing) this.ended("the Claude Code process ended");
    } catch (e) {
      if (this.state !== "closed" && !this.closing) this.ended(String((e as Error)?.message ?? e));
    }
  }

  /**
   * Whether the CLI may be running ahead of the host: the session is idle and
   * every call of the last reply was answered by the CLI itself, so it asks
   * the model again without waiting for the host's continue.
   */
  private holding(): boolean {
    return this.state === "idle" && this.expected.length > 0 && this.expected.every((id) => this.cliAnswered.has(id));
  }

  private hold(m: SDKMessage): void {
    if (m.type === "user" && !m.parent_tool_use_id && Array.isArray(m.message?.content)) {
      // Checked now, not at replay: a call the CLI ran is not left waiting for the host.
      for (const b of m.message.content as { type?: string; tool_use_id?: string; is_error?: boolean }[]) {
        if (b?.type === "tool_result" && b.tool_use_id && this.cliAnswered.has(b.tool_use_id) && b.is_error !== true) {
          this.desync(`the CLI produced a non-error result for ${b.tool_use_id}, a call to a tool this session does not serve`);
          return;
        }
      }
    }
    this.held.push(m);
    if (m.type === "stream_event" && !(m as { parent_tool_use_id?: string | null }).parent_tool_use_id && (m.event as { type?: string } | undefined)?.type === "message_start") {
      this.heldResponses++;
      if (this.heldResponses > MAX_HELD_RESPONSES) this.desync(`the CLI ran ${this.heldResponses} model responses ahead of the host, each calling only tools this session does not serve`);
    }
  }

  /** Replays held messages into the host turn the continue just opened, up to the next point the CLI runs ahead again. */
  private drain(): void {
    while (this.held.length > 0 && !this.holding() && this.state !== "closed") {
      const m = this.held.shift()!;
      this.onMessage(m);
    }
    if (this.held.length === 0) this.heldResponses = 0;
    for (const w of this.holdWaiters.splice(0)) w();
  }

  private ended(why: string): void {
    if (this.state === "active" && this.turn !== undefined) {
      const err = classifyText(why);
      this.failTurn(err.kind === "unknown" ? bridgeError("session_ended", why) : err);
      return;
    }
    this.close(`ended: ${scrub(why)}`);
  }

  private onMessage(m: SDKMessage): void {
    switch (m.type) {
      case "stream_event":
        if ((m as { parent_tool_use_id?: string | null }).parent_tool_use_id) return;
        this.onStreamEvent(m.event as unknown as Record<string, any>);
        return;
      case "assistant": {
        if (m.parent_tool_use_id) return;
        const frame = m as typeof m & { apiError?: string; api_error?: string };
        const msg = m.message as unknown as { stop_reason?: unknown; stop_details?: { category?: unknown; explanation?: unknown } | null } | undefined;
        if (msg?.stop_reason === "refusal") {
          // Normally the stream's message_delta already ended the turn; this
          // covers a refusal that reaches us only as the CLI's error frame.
          this.refused(msg.stop_details?.category, msg.stop_details?.explanation, "assistant frame");
          return;
        }
        if (m.error) {
          const text = textOf(m.message?.content);
          const err = classifyAssistantError(m.error, text, this.rateLimit, frame.apiError ?? frame.api_error);
          if (this.state === "active") this.failTurn(err);
          else this.desync(`API error outside a host turn (${err.kind})`);
          return;
        }
        const id = m.message?.id;
        if (id && !this.seenMessageIds.has(id)) {
          // A response that arrived without stream events (non-streaming
          // fallback): the host has nothing to replay it from.
          if (this.state === "active") this.failTurn(bridgeError("unstreamed", "response arrived without stream events"));
          else this.desync("response outside a host turn");
        }
        return;
      }
      case "user": {
        if (m.parent_tool_use_id) return;
        const content = m.message?.content;
        if (!Array.isArray(content)) return;
        for (const b of content as { type?: string; tool_use_id?: string; is_error?: boolean; content?: unknown }[]) {
          if (b?.type !== "tool_result" || !b.tool_use_id || this.delivered.has(b.tool_use_id)) continue;
          if (this.cliAnswered.has(b.tool_use_id)) {
            // A call the CLI could not run: its answer must be an error. Anything
            // else means it ran something the host never offered.
            if (b.is_error !== true) {
              this.desync(`the CLI produced a non-error result for ${b.tool_use_id}, a call to a tool this session does not serve`);
              return;
            }
            this.deps.log("the CLI answered a call to a tool this session does not serve", { session: this.id, tool_use_id: b.tool_use_id, result: scrub(textOf(b.content)).slice(0, 300) });
            continue;
          }
          this.desync(`the CLI produced a result for ${b.tool_use_id} that the host did not supply`);
          return;
        }
        return;
      }
      case "result": {
        this.resultsSeen++;
        // The result of a CLI turn the host already saw end (message_stop with
        // end_turn) can arrive after the host opened its next turn; only the
        // result of the newest prompt can end the running host turn.
        if (this.state !== "active" || this.resultsSeen < this.promptsPushed) return;
        const r = m as { is_error?: boolean; subtype?: string; result?: string; errors?: string[]; api_error_status?: number | null };
        const text = [r.result, ...(r.errors ?? [])].filter(Boolean).join("; ") || r.subtype || "turn failed";
        if (r.is_error || r.subtype !== "success") this.failTurn(classifyText(text, r.api_error_status ?? undefined, this.rateLimit));
        else this.failTurn(bridgeError("unknown", "the turn ended without a model response"));
        return;
      }
      case "rate_limit_event": {
        const info = rateLimitInfo((m as { rate_limit_info?: unknown }).rate_limit_info);
        if (info) {
          this.rateLimit = { status: info.status, resetsAt: info.resets_at, rateLimitType: info.rate_limit_type };
          if (info.status !== "allowed" || info.is_using_overage || info.overage_in_use) this.deps.log("rate limit", { session: this.id, ...info });
          // The host owns the subscription-wide decision (stop starting new
          // work near the limit or on extra usage); the running turn goes on.
          this.deps.emit({ type: "rate_limit", session: this.id, ...(this.turn !== undefined ? { turn: this.turn } : {}), info });
        }
        return;
      }
      case "system": {
        const sub = (m as { subtype?: string }).subtype;
        if (sub === "compact_boundary") this.deps.log("the CLI compacted the session history", { session: this.id });
        if (sub === "api_retry") this.onApiRetry(m as Record<string, unknown>);
        if (sub === "init") this.onInit(m as { tools?: unknown; model?: unknown });
        if (sub === "model_refusal_fallback") {
          // The CLI retried a refused turn on another model and swapped the
          // session model by itself (SDKModelRefusalFallbackMessage): turns
          // and a model the host never asked for. Its fallback is switched
          // off (env.ts), so this means it ran anyway.
          const f = m as { original_model?: unknown; fallback_model?: unknown };
          this.desync(`the CLI switched models after a refusal on its own (model_refusal_fallback ${scrub(String(f.original_model ?? "?"))} -> ${scrub(String(f.fallback_model ?? "?"))})`);
        }
        if (sub === "model_refusal_no_fallback") {
          // The CLI's structured notice of a refusal it did not retry
          // (SDKModelRefusalNoFallbackMessage). The stream's message_delta has
          // normally ended the turn already and closed the session, so this is
          // only seen when that signal was missing.
          const r = m as { api_refusal_category?: unknown; api_refusal_explanation?: unknown };
          this.refused(r.api_refusal_category, r.api_refusal_explanation, "model_refusal_no_fallback");
        }
        return;
      }
      default:
        return;
    }
  }

  private onStreamEvent(ev: Record<string, any>): void {
    switch (ev?.type) {
      case "message_start": {
        if (this.state !== "active") {
          this.desync("the model started a turn the host did not ask for");
          return;
        }
        if (this.cur && !this.cur.stopped) {
          this.failTurn(bridgeError("stream_restarted", "the response restarted before it finished"));
          return;
        }
        const id = String(ev.message?.id ?? "");
        if (id) this.seenMessageIds.add(id);
        this.cur = { id, stopped: false, stopReason: null, toolUseIds: [], blocks: new Map() };
        this.unbound = [];
        this.forward(ev);
        return;
      }
      case "content_block_start": {
        if (!this.cur || this.state !== "active") return;
        const cb = ev.content_block;
        const blockType = String(cb?.type ?? "");
        if (blockType.endsWith("tool_use")) {
          const name = String(cb?.name ?? "");
          if (blockType !== "tool_use" || !this.names.has(name)) {
            // Not one of the session's own mcp__artex__* tools. A CLI built-in,
            // a server-side tool or another server's tool would run outside
            // ARTEX's sandbox and approvals, so the session goes now, before
            // the CLI can act on it, and the block never reaches the host. Any
            // other name the CLI cannot run: it answers the call with an error
            // itself, and the call goes to the host under a name it cannot run.
            const why = blockType !== "tool_use" ? "it is not a client tool call" : this.mustNotCall(name, String(cb?.id ?? ""));
            if (why) {
              this.desync(`the model called ${blockType} ${scrub(name) || "(unnamed)"}, which is not one of this session's host tools (${why})`);
              return;
            }
            const id = String(cb.id);
            const host = unavailableName(name);
            this.cliAnswered.add(id);
            this.cur.toolUseIds.push(id);
            this.deps.log("the model called a tool this session does not serve; the CLI answers it with an error", { session: this.id, tool: scrub(name), tool_use_id: id, offered: this.opts.tools.length });
            this.forward({ ...ev, content_block: { ...cb, name: host } });
            return;
          }
          const host = this.names.hostName(name);
          this.cur.toolUseIds.push(String(cb.id));
          this.cur.blocks.set(Number(ev.index), { id: String(cb.id), name: host, json: "" });
          this.forward({ ...ev, content_block: { ...cb, name: host } });
          return;
        }
        this.forward(ev);
        return;
      }
      case "content_block_delta": {
        if (!this.cur || this.state !== "active") return;
        if (ev.delta?.type === "input_json_delta") {
          const b = this.cur.blocks.get(Number(ev.index));
          if (b) b.json += String(ev.delta.partial_json ?? "");
        }
        this.forward(ev);
        return;
      }
      case "content_block_stop": {
        if (!this.cur || this.state !== "active") return;
        const b = this.cur.blocks.get(Number(ev.index));
        if (b) {
          this.unbound.push(b);
          for (const w of this.blockWaiters.splice(0)) w();
        }
        this.forward(ev);
        return;
      }
      case "message_delta": {
        if (!this.cur || this.state !== "active") return;
        if (ev.delta?.stop_reason === "refusal") {
          // A safeguard stopped the reply. Neither this delta nor the
          // message_stop is forwarded: the host gets turn_error refusal
          // instead of a turn it would record as the model's answer.
          const details = ev.delta?.stop_details ?? ev.stop_details;
          this.refused(details?.category, details?.explanation, "stream");
          return;
        }
        this.cur.stopReason = ev.delta?.stop_reason ?? this.cur.stopReason;
        this.forward(ev);
        return;
      }
      case "message_stop": {
        if (!this.cur || this.state !== "active") return;
        this.forward(ev);
        this.cur.stopped = true;
        const turn = this.turn!;
        this.expected = [...this.cur.toolUseIds];
        this.state = "idle";
        this.turn = undefined;
        this.deps.emit({ type: "turn_done", session: this.id, turn, stop_reason: this.cur.stopReason, tool_use_ids: [...this.cur.toolUseIds] });
        return;
      }
      case "ping":
        // Nothing to replay, but proof the response is alive: the host's
        // stall timer restarts on every event of the turn, and a long
        // thinking block whose text is not displayed streams only pings.
        if (this.state === "active") this.forward(ev);
        return;
      default:
        return; // unknown events carry nothing the host replays
    }
  }

  /**
   * The CLI will retry a failed API request after a delay
   * (SDKAPIRetryMessage). Reported so the host's stall timer allows for the
   * wait; the CLI keeps the turn.
   */
  private onApiRetry(m: Record<string, unknown>): void {
    if (this.state !== "active" || this.turn === undefined) return;
    const num = (v: unknown) => (typeof v === "number" && Number.isFinite(v) && v >= 0 ? v : undefined);
    const ev = {
      type: "api_retry" as const,
      session: this.id,
      turn: this.turn,
      ...(num(m.attempt) !== undefined ? { attempt: num(m.attempt) } : {}),
      ...(num(m.max_retries) !== undefined ? { max_retries: num(m.max_retries) } : {}),
      ...(num(m.retry_delay_ms) !== undefined ? { retry_delay_ms: num(m.retry_delay_ms) } : {}),
      ...(num(m.error_status) !== undefined ? { error_status: num(m.error_status) } : {}),
    };
    this.deps.log("the CLI retries an API request", { session: this.id, attempt: ev.attempt, retry_delay_ms: ev.retry_delay_ms, error_status: ev.error_status });
    this.deps.emit(ev);
  }

  /**
   * Why a tool_use for a name that is not one of the session's host tools
   * must end the session, or "" when the CLI is bound to answer it with an
   * error and the turn can go on.
   */
  private mustNotCall(name: string, id: string): string {
    if (!name) return "no name";
    if (!id) return "no tool_use id";
    if (this.opts.tools.length === 0) return "the session serves no tools";
    if (isBuiltinToolName(name)) return "a Claude Code built-in";
    if (name.startsWith("mcp__") && !name.startsWith(MODEL_PREFIX)) return "another MCP server's tool";
    if (this.initTools.includes(name)) return "the CLI offers it outside the host tools";
    if (this.cliAnswered.has(id) || this.cur?.toolUseIds.includes(id)) return "a repeated tool_use id";
    const host = unavailableName(name);
    if (this.opts.tools.some((t) => t.name === host)) return "its host-visible name is a host tool";
    return "";
  }

  private forward(event: Record<string, unknown>): void {
    if (this.turn === undefined) return;
    this.deps.emit({ type: "stream", session: this.id, turn: this.turn, event });
  }

  /** The CLI's system/init message: the tools and model the session actually got. */
  private onInit(m: { tools?: unknown; model?: unknown }): void {
    const tools = Array.isArray(m.tools) ? m.tools.filter((t): t is string => typeof t === "string") : [];
    this.initTools = tools.filter((t) => !this.names.has(t));
    const foreign = tools.filter((t) => !t.startsWith(MODEL_PREFIX));
    if (foreign.length > 0) this.deps.log("the CLI offers tools that are not host tools", { session: this.id, tools: foreign });
    this.deps.emit({ type: "session_init", session: this.id, tools, ...(typeof m.model === "string" ? { model: m.model } : {}) });
  }

  // ------------------------------------------------------------ tool handlers

  private async onToolCall(
    params: { name: string; arguments?: Record<string, unknown>; _meta?: Record<string, unknown> },
    extra: { signal: AbortSignal; _meta?: Record<string, unknown> },
  ): Promise<CallToolResult> {
    if (this.state === "closed") return errorResult("session closed");
    // A call of a response held while the CLI ran ahead belongs to the host
    // turn that response is replayed into: wait for it.
    while (!this.isClosed && (this.held.length > 0 || this.holding())) {
      await new Promise<void>((r) => this.holdWaiters.push(r));
    }
    if (this.isClosed) return errorResult("session closed");
    const metaId = pickString(params._meta?.[TOOL_USE_ID_META]) ?? pickString(extra._meta?.[TOOL_USE_ID_META]);
    let id = metaId;
    if (id) {
      this.unbound = this.unbound.filter((b) => b.id !== id);
    } else {
      id = await this.correlate(params.name, params.arguments ?? {});
    }
    if (this.isClosed) return errorResult("session closed");
    if (!id) {
      this.desync(`cannot tell which tool call ${params.name} belongs to`);
      return errorResult("bridge error: cannot correlate this call");
    }
    const known = this.cur?.toolUseIds.includes(id) ?? false;
    if (!known) {
      this.desync(`the CLI ran tool call ${id}, which the host never saw`);
      return errorResult("bridge error: unknown tool call");
    }
    const early = this.ready.get(id);
    if (early) {
      this.ready.delete(id);
      this.delivered.add(id);
      return early;
    }
    const callId = id;
    return new Promise<CallToolResult>((resolve) => {
      const onAbort = () => {
        if (!this.parked.has(callId)) return;
        this.parked.delete(callId);
        resolve(errorResult("cancelled"));
        // Our own interrupt/close aborts handlers too; anything else is the CLI
        // giving up on the call (its tool timeout), after which it continues
        // the conversation without the host.
        if (!this.closing) this.desync(`the CLI abandoned tool call ${callId}: ${scrub(String(extra.signal.reason ?? "aborted"))}`);
      };
      this.parked.set(callId, {
        resolve: (r) => {
          extra.signal.removeEventListener("abort", onAbort);
          resolve(r);
        },
      });
      if (extra.signal.aborted) onAbort();
      else extra.signal.addEventListener("abort", onAbort, { once: true });
    });
  }

  /** Hands a host result to a parked handler, or keeps it until the handler fires. */
  private settle(id: string, result: CallToolResult): void {
    const p = this.parked.get(id);
    if (p) {
      this.parked.delete(id);
      this.delivered.add(id);
      p.resolve(result);
      return;
    }
    this.ready.set(id, result);
  }

  /** Fallback when the CLI sends no tool_use_id: match (name, canonical args) against streamed blocks. */
  private async correlate(hostName: string, args: unknown): Promise<string | undefined> {
    const want = canonicalJson(args);
    const find = (): string | undefined => {
      const i = this.unbound.findIndex((b) => b.name === hostName && canonicalJson(parseJson(b.json)) === want);
      return i < 0 ? undefined : this.unbound.splice(i, 1)[0].id;
    };
    const deadline = Date.now() + (this.deps.correlateWaitMs ?? 10_000);
    for (;;) {
      const hit = find();
      if (hit || this.state === "closed") return hit;
      const left = deadline - Date.now();
      if (left <= 0) return undefined;
      // The control request can overtake the stream event that completes the block.
      await Promise.race([new Promise<void>((r) => this.blockWaiters.push(r)), sleep(left)]);
    }
  }

  // ------------------------------------------------------------ failure paths

  private failTurn(err: BridgeError): void {
    if (this.state === "closed") return;
    const turn = this.turn;
    this.turn = undefined;
    if (turn !== undefined) this.deps.emit({ type: "turn_error", session: this.id, turn, error: err });
    this.close(`turn failed: ${err.kind}`);
  }

  /**
   * A refused reply. Reported once: whichever signal arrives first (the
   * stream's message_delta, the CLI's model_refusal_no_fallback notice, its
   * refusal error frame) fails the turn and closes the session, so the others
   * are never read. Outside a host turn the session no longer matches the
   * host's history, which is a desync.
   */
  private refused(category: unknown, explanation: unknown, via: string): void {
    if (this.state === "closed") return;
    const err = refusalError(category);
    this.deps.log("the model refused the turn", {
      session: this.id,
      via,
      ...(err.category ? { category: err.category } : {}),
      ...(typeof explanation === "string" && explanation ? { explanation: scrub(explanation) } : {}),
    });
    if (this.state === "active" && this.turn !== undefined) {
      this.failTurn(err);
      return;
    }
    this.desync(`a refusal (${via}) arrived outside a host turn`);
  }

  private desync(why: string): void {
    if (this.state === "closed") return;
    this.deps.log("desync, closing session", { session: this.id, why });
    if (this.state === "active" && this.turn !== undefined) {
      this.failTurn(bridgeError("desync", why));
      return;
    }
    this.close(`desync: ${scrub(why)}`);
  }
}

function userMessage(blocks: TextBlock[]): SDKUserMessage {
  return {
    type: "user",
    message: { role: "user", content: blocks.map((b) => ({ type: "text" as const, text: b.text })) },
    parent_tool_use_id: null,
  };
}

function errorResult(text: string): CallToolResult {
  return { content: [{ type: "text", text }], isError: true };
}

function pickString(v: unknown): string | undefined {
  return typeof v === "string" && v ? v : undefined;
}

function parseJson(s: string): unknown {
  if (!s.trim()) return {};
  try {
    return JSON.parse(s);
  } catch {
    return undefined;
  }
}

/**
 * Copies the fields of an SDKRateLimitInfo the host uses, with their declared
 * types checked. Undefined when there is no usable status.
 */
export function rateLimitInfo(raw: unknown): RateLimitInfo | undefined {
  if (!raw || typeof raw !== "object") return undefined;
  const r = raw as Record<string, unknown>;
  if (typeof r.status !== "string" || !r.status) return undefined;
  const num = (v: unknown) => (typeof v === "number" && Number.isFinite(v) ? v : undefined);
  const str = (v: unknown) => (typeof v === "string" && v ? scrub(v) : undefined);
  const bool = (v: unknown) => (typeof v === "boolean" ? v : undefined);
  const out: RateLimitInfo = { status: scrub(r.status) };
  const fields: [keyof RateLimitInfo, unknown][] = [
    ["resets_at", num(r.resetsAt)],
    ["rate_limit_type", str(r.rateLimitType)],
    ["utilization", num(r.utilization)],
    ["surpassed_threshold", num(r.surpassedThreshold)],
    ["is_using_overage", bool(r.isUsingOverage)],
    ["overage_in_use", bool(r.overageInUse)],
    ["overage_status", str(r.overageStatus)],
  ];
  for (const [k, v] of fields) if (v !== undefined) (out as unknown as Record<string, unknown>)[k] = v;
  return out;
}

function textOf(content: unknown): string {
  if (typeof content === "string") return content;
  if (!Array.isArray(content)) return "";
  return content
    .filter((b) => b && typeof b === "object" && (b as { type?: string }).type === "text")
    .map((b) => String((b as { text?: unknown }).text ?? ""))
    .join(" ");
}
