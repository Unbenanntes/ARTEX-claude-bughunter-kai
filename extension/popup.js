const $ = (id) => document.getElementById(id);

async function refreshState() {
  const st = await chrome.runtime.sendMessage({ type: "getState" });
  const lines = [];
  lines.push(st.capturing
    ? `● Recording tab ${st.tabId}`
    : "○ Not recording");
  lines.push(`ingested: ${st.ingested} · queued: ${st.queued} · failed: ${st.failed}`);
  if (st.lastError) lines.push(st.lastError);
  $("status").textContent = lines.join("\n");
  $("error").textContent = st.capturing ? "" : (st.lastError || "");
}

// tokenProblem returns why token must not be saved, or "" when it may. Only a
// scoped API token (traffic:ingest) belongs here, never a console session.
function tokenProblem(token) {
  if (token === "" || token.startsWith("artex_pat_")) return "";
  return "Use an API token with the traffic:ingest scope (System settings → API tokens in ARTEX); it starts with artex_pat_.";
}

// serverUrlProblem returns why url must not be saved, or "" when it may. The
// ingest token and every captured request and response go to this URL, so
// plain http is only accepted for this machine (loopback), where nothing on
// the network can read or alter it.
function serverUrlProblem(url) {
  if (url === "") return "";
  let u;
  try {
    u = new URL(url);
  } catch {
    return "Not a valid URL.";
  }
  if (u.protocol === "https:") return "";
  if (u.protocol !== "http:") return "Use an http:// or https:// URL.";
  const host = u.hostname.toLowerCase().replace(/\.$/, "");
  const loopback =
    host === "localhost" ||
    host.endsWith(".localhost") ||
    /^127(\.\d{1,3}){3}$/.test(host) ||
    host === "[::1]";
  return loopback
    ? ""
    : "Refusing plain http:// to a remote host: the ingest token and captured traffic would cross the network unencrypted. Use https:// (for example through a TLS reverse proxy) or an SSH tunnel to localhost.";
}

$("save").addEventListener("click", async () => {
  const serverUrl = $("serverUrl").value.trim();
  const token = $("token").value.trim();
  const problem = serverUrlProblem(serverUrl) || tokenProblem(token);
  if (problem) {
    $("error").textContent = problem;
    return;
  }
  $("error").textContent = "";
  await chrome.storage.local.set({ serverUrl, token });
  $("save").textContent = "Saved ✓";
  setTimeout(() => ($("save").textContent = "Save settings"), 1200);
});

$("start").addEventListener("click", async () => {
  const out = await chrome.runtime.sendMessage({ type: "start" });
  if (out && out.ok === false) $("error").textContent = out.error || "failed to start";
  refreshState();
});

$("stop").addEventListener("click", async () => {
  await chrome.runtime.sendMessage({ type: "stop" });
  refreshState();
});

$("flush").addEventListener("click", async () => {
  await chrome.runtime.sendMessage({ type: "flushNow" });
  refreshState();
});

(async () => {
  const { serverUrl = "", token = "" } = await chrome.storage.local.get(["serverUrl", "token"]);
  $("serverUrl").value = serverUrl;
  $("token").value = token;
  refreshState();
  setInterval(refreshState, 1500);
})();
