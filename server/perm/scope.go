package perm

import "strings"

// Scope limits what an API token may reach. A browser or password session
// has no scope (ScopeNone) and reaches every route its Perm allows; an API
// token carries exactly one of the named scopes below and reaches only the
// routes that scope allows (Allows). Server.requirePerm applies it to every
// perm.Authenticated route.
type Scope string

const (
	// ScopeNone is a session: no limit beyond the route's Perm.
	ScopeNone Scope = ""
	// ScopeRead allows GET and HEAD on authenticated routes, except the
	// routes in readDenied. For read-oriented clients such as
	// artex-mcp-server without its two operator tools.
	ScopeRead Scope = "read"
	// ScopeTrafficIngest allows POST /api/traffic/ingest only: the browser
	// extension uploads captured traffic and reads nothing.
	ScopeTrafficIngest Scope = "traffic:ingest"
	// ScopeMCP is ScopeRead plus the two writes artex-mcp-server's operator
	// tools make: create a task and start a finding retest.
	ScopeMCP Scope = "mcp"
)

// TokenScopes are the scopes an API token can be created with, in the order
// the console lists them.
var TokenScopes = []Scope{ScopeRead, ScopeMCP, ScopeTrafficIngest}

// ValidTokenScope reports whether s is a scope an API token can carry.
func ValidTokenScope(s Scope) bool {
	for _, v := range TokenScopes {
		if s == v {
			return true
		}
	}
	return false
}

// readDenied are GET routes a read scope does not reach: the API token list
// (token management needs a session) and the credentials stored for a task,
// which are secrets rather than results.
var readDenied = map[string]bool{
	"GET /api/api-tokens":             true,
	"GET /api/tasks/{id}/credentials": true,
}

// mcpWrites are the writes ScopeMCP allows on top of ScopeRead.
var mcpWrites = map[string]bool{
	"POST /api/tasks": true,
	"POST /api/exploration/findings/{id}/retests": true,
}

// Allows reports whether a principal with scope s may make a request with
// method to the route registered as pattern ("METHOD /path", see
// Server.handle). ScopeNone allows everything; an unknown scope nothing.
func (s Scope) Allows(method, pattern string) bool {
	switch s {
	case ScopeNone:
		return true
	case ScopeTrafficIngest:
		return method == "POST" && pattern == "POST /api/traffic/ingest"
	case ScopeRead:
		return readAllows(method, pattern)
	case ScopeMCP:
		return readAllows(method, pattern) || (method == "POST" && mcpWrites[pattern])
	}
	return false
}

// readAllows: GET or HEAD (a GET pattern also serves HEAD) to a GET route
// outside readDenied.
func readAllows(method, pattern string) bool {
	if method != "GET" && method != "HEAD" {
		return false
	}
	return strings.HasPrefix(pattern, "GET ") && !readDenied[pattern]
}
