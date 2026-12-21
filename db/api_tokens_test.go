package db

import (
	"errors"
	"strings"
	"testing"
)

// API tokens are stored by hash with their user, listed without the hash,
// touched and deleted by id; a disabled user gets none and its tokens read as
// disabled; the table refuses an unknown scope and a hash that is not hex
// SHA-256.
func TestAPITokens(t *testing.T) {
	_, d := openScratch(t, "apitokens")
	u, err := d.CreateUser(NewUser{Username: "token-owner"})
	if err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("ab", 32)
	tok, err := d.CreateAPIToken(u.ID, "  extension  ", "traffic:ingest", hash)
	if err != nil {
		t.Fatal(err)
	}
	if tok.ID == 0 || tok.UserID != u.ID || tok.Username != "token-owner" || tok.Name != "extension" ||
		tok.Scope != "traffic:ingest" || tok.LastUsedAt != nil || tok.CreatedAt.IsZero() {
		t.Fatalf("created %+v", tok)
	}

	got, err := d.GetAPITokenByHash(hash)
	if err != nil || got == nil || got.ID != tok.ID || got.UserDisabled {
		t.Fatalf("by hash: %+v, %v", got, err)
	}
	if got, err := d.GetAPITokenByHash(strings.Repeat("cd", 32)); err != nil || got != nil {
		t.Fatalf("unknown hash: %+v, %v", got, err)
	}

	if ok, err := d.TouchAPIToken(tok.ID); err != nil || !ok {
		t.Fatalf("touch: %v, %v", ok, err)
	}
	list, err := d.ListAPITokens()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range list {
		if row.ID == tok.ID {
			found = true
			if row.LastUsedAt == nil {
				t.Error("last_used_at not set by the touch")
			}
		}
	}
	if !found {
		t.Fatalf("list %+v misses the token", list)
	}

	for name, c := range map[string]struct{ name, scope, hash string }{
		"unknown scope": {"x", "admin", strings.Repeat("01", 32)},
		"plain token":   {"x", "read", "artex_pat_not-a-hash"},
		"same hash":     {"x", "read", hash},
	} {
		if _, err := d.CreateAPIToken(u.ID, c.name, c.scope, c.hash); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for _, name := range []string{"", "   ", "a\nb", strings.Repeat("n", APITokenNameMaxChars+1)} {
		if _, err := d.CreateAPIToken(u.ID, name, "read", strings.Repeat("02", 32)); !errors.Is(err, ErrAPITokenInvalid) {
			t.Errorf("name %q: err=%v, want ErrAPITokenInvalid", name, err)
		}
	}

	if ok, err := d.DisableUser(u.ID); err != nil || !ok {
		t.Fatalf("disable: %v, %v", ok, err)
	}
	if got, err := d.GetAPITokenByHash(hash); err != nil || got == nil || !got.UserDisabled {
		t.Fatalf("token of a disabled user: %+v, %v", got, err)
	}
	if _, err := d.CreateAPIToken(u.ID, "late", "read", strings.Repeat("03", 32)); !errors.Is(err, ErrUserDisabled) {
		t.Errorf("token for a disabled user: err=%v, want ErrUserDisabled", err)
	}

	if ok, err := d.DeleteAPIToken(tok.ID); err != nil || !ok {
		t.Fatalf("delete: %v, %v", ok, err)
	}
	if ok, err := d.DeleteAPIToken(tok.ID); err != nil || ok {
		t.Fatalf("second delete: %v, %v", ok, err)
	}
	if got, err := d.GetAPITokenByHash(hash); err != nil || got != nil {
		t.Fatalf("deleted token: %+v, %v", got, err)
	}
	if ok, err := d.TouchAPIToken(tok.ID); err != nil || ok {
		t.Fatalf("touch of a deleted token: %v, %v", ok, err)
	}
}
