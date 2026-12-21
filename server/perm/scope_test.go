package perm

import "testing"

func TestScopeAllows(t *testing.T) {
	for _, tc := range []struct {
		scope   Scope
		method  string
		pattern string
		want    bool
	}{
		{ScopeNone, "DELETE", "DELETE /api/tasks/{id}", true},
		{ScopeRead, "GET", "GET /api/tasks", true},
		{ScopeRead, "HEAD", "GET /api/tasks", true},
		{ScopeRead, "POST", "POST /api/tasks", false},
		{ScopeRead, "GET", "GET /api/api-tokens", false},
		{ScopeRead, "GET", "GET /api/tasks/{id}/credentials", false},
		// A method that does not match the pattern's is never allowed.
		{ScopeRead, "GET", "POST /api/tasks", false},
		{ScopeMCP, "GET", "GET /api/tasks", true},
		{ScopeMCP, "POST", "POST /api/tasks", true},
		{ScopeMCP, "POST", "POST /api/exploration/findings/{id}/retests", true},
		{ScopeMCP, "POST", "POST /api/mcp", false},
		{ScopeMCP, "DELETE", "DELETE /api/tasks/{id}", false},
		{ScopeMCP, "GET", "GET /api/api-tokens", false},
		{ScopeTrafficIngest, "POST", "POST /api/traffic/ingest", true},
		{ScopeTrafficIngest, "GET", "GET /api/traffic/stream", false},
		{ScopeTrafficIngest, "POST", "POST /api/tasks", false},
		{Scope("admin"), "GET", "GET /api/tasks", false},
	} {
		if got := tc.scope.Allows(tc.method, tc.pattern); got != tc.want {
			t.Errorf("%q.Allows(%s, %q) = %v, want %v", tc.scope, tc.method, tc.pattern, got, tc.want)
		}
	}
	for _, s := range TokenScopes {
		if !ValidTokenScope(s) {
			t.Errorf("%q is listed but not valid", s)
		}
	}
	if ValidTokenScope(ScopeNone) || ValidTokenScope("admin") {
		t.Error("a token can carry no scope or an unknown one")
	}
}
