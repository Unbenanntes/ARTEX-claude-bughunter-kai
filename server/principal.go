package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Autumn-27/artex/server/perm"
)

// AuthMethod says how a principal signed in.
type AuthMethod string

const (
	// AuthPassword is a session token from a password login or the first-time
	// setup, backed by a user_sessions row.
	AuthPassword AuthMethod = "password"
	// AuthLegacyToken is a token from a release before session rows. It has
	// no session id, so logout cannot revoke it (legacyTokenOK).
	AuthLegacyToken AuthMethod = "legacy_token"
	// AuthAPIToken is a scoped API token (api_tokens.go). It has no session
	// id and a Scope that requirePerm enforces.
	AuthAPIToken AuthMethod = "api_token"
)

// Principal is the authenticated caller of a request. principalForToken
// builds it from the verified credential (the bearer token or the session
// cookie, see authenticate) and its session or API token row only: no
// other header, query parameter or body field can set or change it. requireAuth
// (or requirePerm, for an authenticated route under a path requireAuth
// exempts) resolves it once per request and puts it in the request context;
// handlers read it with requestPrincipal. It is built for each request and
// never cached.
type Principal struct {
	UserID   int64  // users.id
	Username string // the token subject, equal to the session row's user name
	// SessionID is the token's jti, "" for AuthLegacyToken. It must not be
	// sent to a client: GET /api/me leaves it out.
	SessionID string
	Method    AuthMethod
	IssuedAt  time.Time // the token's iat; an API token's creation time
	ExpiresAt time.Time // the token's exp; zero for an API token
	// Scope limits an API token to some routes (perm.Scope.Allows);
	// perm.ScopeNone for a session.
	Scope perm.Scope
	// APITokenID is the api_tokens row of an AuthAPIToken principal.
	APITokenID int64
}

// principalKey is the context key of the request's Principal. It is
// unexported, so only this package can set the value.
type principalKey struct{}

// withPrincipal returns r with p in its context.
func withPrincipal(r *http.Request, p Principal) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), principalKey{}, p))
}

// requestPrincipal returns the principal resolved for r. ok is false when r
// did not pass a session check: a public route, or a handler called directly.
// The Principal is a copy, so a handler cannot change it for the next one.
func requestPrincipal(r *http.Request) (Principal, bool) {
	p, ok := r.Context().Value(principalKey{}).(Principal)
	return p, ok
}

var (
	// errNoToken: the request has no bearer token and no session cookie.
	errNoToken = errors.New("no session token")
	// errInvalidSession: the token is malformed, expired, signed with another
	// key or for another password version, or its session row is missing,
	// revoked, expired, of another user or of a disabled user.
	errInvalidSession = errors.New("session token is invalid or expired")
	// errCSRF: the request carries the session cookie but fails the CSRF
	// check (cookieRequestAllowed).
	errCSRF = errors.New("cross-site request refused")
)

// authenticate resolves the principal of r from its credential
// (requestCredential: the bearer header, else the session cookie) and the
// credential's session or API token row (principalForToken). This is the
// only place a request's session is checked; everything after it reads
// requestPrincipal. A credential from the cookie must pass the CSRF check
// first (cookieRequestAllowed, errCSRF) and must be a session token: an API
// token is accepted from the Authorization header only. The error is
// errNoToken or errInvalidSession when r has no valid session, errCSRF, and
// the store error when the row could not be read.
func (s *Server) authenticate(r *http.Request) (Principal, error) {
	tok, fromCookie := s.requestCredential(r)
	if tok == "" {
		return Principal{}, errNoToken
	}
	if fromCookie {
		if !cookieRequestAllowed(r) {
			return Principal{}, errCSRF
		}
		if isAPIToken(tok) {
			return Principal{}, errInvalidSession
		}
	}
	return s.principalForToken(tok)
}

// writeAuthError answers a failed authenticate: 401 without a valid session,
// 403 for a failed CSRF check, 503 when the session store could not be read.
// The console signs out on a 401 only, so a database outage must not answer
// 401.
func writeAuthError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errCSRF):
		writeErr(w, 403, "Cross-site request refused: a request authenticated by the session cookie needs the "+csrfHeader+" header and must come from the console's own origin")
	case errors.Is(err, errNoToken):
		writeErr(w, 401, "Unauthorized")
	case errors.Is(err, errInvalidSession):
		writeErr(w, 401, "token is invalid or expired")
	default:
		writeErr(w, 503, errDataSourceUnavailable)
	}
}

// meResponse is the body of GET /api/me: the public fields of a Principal.
// It has no session id and no token.
type meResponse struct {
	ID         int64      `json:"id"`
	Username   string     `json:"username"`
	AuthMethod AuthMethod `json:"auth_method"`
	IssuedAt   time.Time  `json:"issued_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	Scope      perm.Scope `json:"scope,omitempty"` // API tokens only
}

// GET /api/me — the signed-in user of the request's session: user id, user
// name, how the session was signed in ("password", or "legacy_token" for a
// token from before session rows) and when its token was issued and expires.
// The session id and the token are never returned. Without a valid session
// requireAuth answers 401, and 503 when the session store cannot be read.
// The answer is not cached (Cache-Control: no-store).
func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	p, ok := requestPrincipal(r)
	if !ok {
		writeErr(w, 401, "Unauthorized")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, meResponse{
		ID:         p.UserID,
		Username:   p.Username,
		AuthMethod: p.Method,
		IssuedAt:   p.IssuedAt.UTC(),
		ExpiresAt:  p.ExpiresAt.UTC(),
		Scope:      p.Scope,
	})
}
