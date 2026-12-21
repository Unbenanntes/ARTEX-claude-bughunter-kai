// Tool-name mapping between the host and the model. Host tools are served by an
// in-process MCP server; the CLI shows them to the model as
// mcp__<server>__<tool>, with every character outside [A-Za-z0-9_-] replaced by
// "_". Nothing the host sees may carry that prefix.

export const SERVER_NAME = "artex";
export const MODEL_PREFIX = `mcp__${SERVER_NAME}__`;

/**
 * The CLI's built-in tools, denied by name as a second layer behind `tools: []`
 * (which already removes them): if a future CLI ignored or reinterpreted the
 * empty tool list, the model must still not get a shell, file access or web
 * access of its own. Copied from BUILTIN_TOOL_NAMES of the pinned SDK
 * (0.3.337), plus its LEGACY_TOOL_NAME_ALIASES; a test fails when the SDK lists
 * a tool this list lacks, so an SDK upgrade has to revisit it.
 */
export const CLI_BUILTIN_TOOLS: readonly string[] = [
  "Agent", "Artifact", "AskUserQuestion", "Bash", "ClaudeDesign", "CronCreate", "CronDelete", "CronList", "Edit",
  "EndConversation", "EnterPlanMode", "EnterWorktree", "ExitPlanMode", "ExitWorktree", "Glob", "Grep", "ListAgents",
  "ListMcpResourcesTool", "LSP", "Monitor", "NotebookEdit", "OfferChromeSetup", "PowerShell", "Projects", "propose_skills",
  "PushNotification", "Read", "ReadMcpResourceDirTool", "ReadMcpResourceTool", "ReadNotifications", "RemoteTrigger",
  "ReportFindings", "ScheduleWakeup", "SendFeedback", "SendMessage", "SendUserFile", "SendUserMessage", "SetGoal",
  "ShareOnboardingGuide", "ShowOnboardingRolePicker", "Skill", "SubagentHandback", "TaskCreate", "TaskGet", "TaskList",
  "TaskStop", "TaskUpdate", "TodoWrite", "ToolSearch", "WaitForMcpServers", "WebFetch", "WebSearch", "Workflow", "Write",
  // Legacy names the CLI still maps onto the tools above.
  "Task", "KillShell", "KillBash", "ListPeers", "Brief", "ListMcpResources", "ReadMcpResource", "ReadMcpResourceDir", "ProposeGoal",
];

/**
 * Host-visible name of a tool call the CLI answered itself: the model named a
 * tool this session does not serve (a bare host name such as `node_detail`, a
 * host tool that is not offered in this session), the CLI replied with its own
 * "No such tool available" error, and the call reaches the host under this
 * prefix plus the name the model used. No host tool carries the prefix, so the
 * host cannot run the call either: it answers with its own unknown-tool error
 * and that answer is discarded (the CLI's is already in the session).
 */
export const UNAVAILABLE_PREFIX = "unavailable__";

/** Tool names the Messages API accepts in history: [A-Za-z0-9_-]{1,128}. */
const MAX_TOOL_NAME = 128;

/** The host-visible name of a call to a name the session does not serve (see UNAVAILABLE_PREFIX). */
export function unavailableName(modelName: string): string {
  return (UNAVAILABLE_PREFIX + mcpSafeName(modelName)).slice(0, MAX_TOOL_NAME);
}

/** Whether name is a CLI built-in or a legacy alias of one; case is ignored, to stay on the safe side. */
export function isBuiltinToolName(name: string): boolean {
  const n = name.toLowerCase();
  return CLI_BUILTIN_TOOLS.some((b) => b.toLowerCase() === n);
}

/** The CLI's MCP name normalization. */
export function mcpSafeName(name: string): string {
  return name.replace(/[^a-zA-Z0-9_-]/g, "_");
}

export class ToolNameMap {
  private readonly byModelName = new Map<string, string>();
  /** Host names that normalize to the same model-visible name (cannot be told apart). */
  readonly collisions: string[] = [];

  constructor(hostNames: string[]) {
    for (const n of hostNames) {
      const m = this.modelName(n);
      const prev = this.byModelName.get(m);
      if (prev !== undefined && prev !== n) this.collisions.push(`${prev} / ${n}`);
      else this.byModelName.set(m, n);
    }
  }

  /** Whether a model-visible name is one of this session's registered host tools (exact match, no prefix guessing). */
  has(modelName: string): boolean {
    return this.byModelName.has(modelName);
  }

  /** What the model sees for a host tool. */
  modelName(hostName: string): string {
    return MODEL_PREFIX + mcpSafeName(hostName);
  }

  /** What the host must see for a model-visible name: the registered tool, or the name with the prefix stripped. */
  hostName(modelName: string): string {
    const known = this.byModelName.get(modelName);
    if (known !== undefined) return known;
    return modelName.startsWith(MODEL_PREFIX) ? modelName.slice(MODEL_PREFIX.length) : modelName;
  }
}
