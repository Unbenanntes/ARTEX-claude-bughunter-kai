package sandbox

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateEnvRefusesReservedNames(t *testing.T) {
	for _, k := range []string{"PATH", "path", "HTTP_PROXY", "https_proxy", "All_Proxy", "no_proxy",
		"SSL_CERT_FILE", "curl_ca_bundle", "REQUESTS_CA_BUNDLE", "GIT_SSL_CAINFO", "node_extra_ca_certs",
		"LD_PRELOAD", "LD_LIBRARY_PATH", "ld_audit", "BASH_ENV", "env", "GCONV_PATH", "PythonPath",
		"SHELLOPTS", "PS4", "NODE_OPTIONS", "PERL5OPT", "GIT_SSH_COMMAND", "GLIBC_TUNABLES"} {
		if err := ValidateEnv(map[string]string{k: "x"}); !errors.Is(err, ErrBadRequest) {
			t.Errorf("ValidateEnv(%s) = %v", k, err)
		}
		// The panel drops them instead of sending a request the runner refuses.
		if got := FilterPanelEnv([]string{k + "=x", "TZ=1"}); len(got) != 1 || got["TZ"] != "1" {
			t.Errorf("FilterPanelEnv kept %s: %v", k, got)
		}
	}
	if err := ValidateEnv(map[string]string{"PYTHONUNBUFFERED": "1", "LANGUAGE": "en", "ENVIRONMENT": "x"}); err != nil {
		t.Fatalf("ordinary names refused: %v", err)
	}
}

func TestValidateExecRequestFiltersScopeEntries(t *testing.T) {
	req := ExecRequest{Argv: []string{"true"},
		ScopeDomains: []string{"example.com", "a.example,evil.example", "*.example.org", "a.example evil", "",
			"example.com:8443", "https://x", "api-*.example.com", "xn--bcher-kva.example", "bücher.example", "host_1.lab.", strings.Repeat("a", 254)},
		ScopeCIDRs: []string{"203.0.113.0/24", "1.2.3.4/32,10.0.0.0/8", "10.0.0.0/33", " 10.0.0.1", "198.51.100.7", "2001:db8::/32",
			"fe80::1%eth0,10.0.0.0/8", "::1%a,0.0.0.0/0", "fe80::1%eth0", "203.0.113.9/24", "::ffff:10.1.0.0/112", "::ffff:198.51.100.8"}}
	if err := ValidateExecRequest(&req); err != nil {
		t.Fatalf("invalid entries failed the request: %v", err)
	}
	// Invalid entries are dropped whole (never split at the comma); valid ones stay.
	if got := strings.Join(req.ScopeDomains, " "); got != "example.com *.example.org xn--bcher-kva.example bücher.example host_1.lab." {
		t.Errorf("domains = %q", got)
	}
	// An IPv6 zone may hold any text, commas included, so zoned addresses are
	// dropped; entries are passed on in canonical form, mapped ones as IPv4.
	if got := strings.Join(req.ScopeCIDRs, " "); got != "203.0.113.0/24 198.51.100.7 2001:db8::/32 203.0.113.0/24 10.1.0.0/16 198.51.100.8" {
		t.Errorf("CIDRs = %q", got)
	}
	long := make([]string, MaxScopeBytes/200)
	for i := range long {
		long[i] = strings.Repeat("a", 240) + ".example"
	}
	if err := ValidateExecRequest(&ExecRequest{Argv: []string{"true"}, ScopeDomains: long}); !errors.Is(err, ErrBadRequest) {
		t.Errorf("%d bytes of scope accepted: %v", joinedLen(long), err)
	}
	many := make([]string, MaxScopeEntries+1)
	for i := range many {
		many[i] = "a.example"
	}
	for _, req := range []ExecRequest{{ScopeDomains: many}, {ScopeCIDRs: many}} {
		req.Argv = []string{"true"}
		if err := ValidateExecRequest(&req); !errors.Is(err, ErrBadRequest) {
			t.Errorf("%d scope entries accepted: %v", len(many), err)
		}
	}
}

// The panel's own environment holds the database URL and the model keys; none
// of it reaches a worker, whatever its exact name. Ordinary variables and the
// ones a command legitimately needs still pass.
func TestFilterPanelEnvDropsCredentialNames(t *testing.T) {
	dropped := []string{
		"DATABASE_URL", "database_url", "REDIS_DSN", "SENTRY_DSN", "SHODANAPIKEY", "Shodan_ApiKey",
		"SECRET_KEY_BASE", "MY_SECRET_VALUE", "SMTP_PASSWORD_FILE", "DB_PASSWD", "FTP_PASS",
		"GOOGLE_APPLICATION_CREDENTIALS", "AZURE_CREDENTIALS_JSON", "DOCKER_CREDENTIAL_HELPER",
		"ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN", "OPENAI_BASE_URL", "OPENAI_ORG_ID",
		"CLAUDE_CODE_OAUTH_TOKEN", "GITHUB_TOKEN", "AWS_PROFILE", "PGSERVICE", "ARTEX_PG_DSN",
	}
	kept := []string{"LANG", "TERM", "TZ", "PYTHONUNBUFFERED", "LC_ALL", "LC_CTYPE", "NODE_USE_ENV_PROXY"}
	var env []string
	for _, k := range append(append([]string{}, dropped...), kept...) {
		env = append(env, k+"=x")
	}
	got := FilterPanelEnv(env)
	for _, k := range dropped {
		if _, ok := got[k]; ok {
			t.Errorf("FilterPanelEnv kept %s", k)
		}
	}
	for _, k := range kept {
		if got[k] != "x" {
			t.Errorf("FilterPanelEnv dropped %s", k)
		}
	}
	// The runner's contract is unchanged: an MCP profile may still set these.
	if err := ValidateEnv(map[string]string{"OPENAI_BASE_URL": "http://llm.lab", "SENTRY_DSN": "x"}); err != nil {
		t.Errorf("ValidateEnv refused a name outside the contract: %v", err)
	}
}

// FilterPanelEnv is an allowlist: a variable the panel has no reason to pass
// stays on the panel whatever its name, and the denylist still applies to the
// allowlisted names.
func TestFilterPanelEnvIsAllowlist(t *testing.T) {
	env := []string{
		// What the agent run's Bash env holds (agent.proxyEnvForTask, agent.taskEnv).
		"HTTP_PROXY=http://u:p@127.0.0.1:8080", "https_proxy=http://u:p@127.0.0.1:8080", "ALL_PROXY=x", "all_proxy=x",
		"NODE_USE_ENV_PROXY=1", "SSL_CERT_FILE=/data/traffic/_ca/ca.crt", "CURL_CA_BUNDLE=/c", "REQUESTS_CA_BUNDLE=/c",
		"GIT_SSL_CAINFO=/c", "NODE_EXTRA_CA_CERTS=/c", "ARTEX_EXEC_TASK=42",
		// Ordinary names outside the allowlist.
		"TARGET_URL=x", "KEEP=1", "HOSTNAME=panel", "USER=artex", "SHELL=/bin/bash", "PWD=/opt/artex", "OLDPWD=/",
		"JWT_KEY_FILE=/keys/jwt.key", "PRIVATE_KEY_PEM=x", "DB_HOST=postgres", "KUBECONFIG=/k", "DOCKER_HOST=unix:///x",
		"node_use_env_proxy=1", "Lang=x", "LC_=x",
		// Allowlisted shape, credential name: the denylist still drops it.
		"LC_PASSWORD=x", "LC_API_TOKEN=x",
		// Allowlisted.
		"LANG=C.UTF-8", "LC_ALL=C.UTF-8", "TERM=xterm", "PAGER=cat", "DEBIAN_FRONTEND=noninteractive",
	}
	got := FilterPanelEnv(env)
	want := map[string]string{"NODE_USE_ENV_PROXY": "1", "LANG": "C.UTF-8", "LC_ALL": "C.UTF-8", "TERM": "xterm",
		"PAGER": "cat", "DEBIAN_FRONTEND": "noninteractive"}
	if len(got) != len(want) {
		t.Fatalf("FilterPanelEnv = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("FilterPanelEnv = %v, want %v", got, want)
		}
	}
	// Every allowlisted name is one the runner accepts, so the panel never
	// sends a request the runner refuses.
	for k := range panelEnvAllowlist {
		if err := ValidateEnv(map[string]string{k: "x"}); err != nil {
			t.Errorf("allowlisted %s refused by the runner: %v", k, err)
		}
	}
	// MCP profiles are validated by the runner's contract only, never by the
	// panel allowlist.
	if err := ValidateEnv(map[string]string{"TARGET_URL": "x", "SHODAN_HOST": "x", "OPENAI_BASE_URL": "http://llm.lab"}); err != nil {
		t.Errorf("ValidateEnv refused an MCP profile name: %v", err)
	}
}
