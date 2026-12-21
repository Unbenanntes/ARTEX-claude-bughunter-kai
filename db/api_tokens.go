package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// API tokens (fork migration 0003_api_tokens.sql). The server generates the
// token, shows it once and stores only its SHA-256 here (server/api_tokens.go).
// Every read joins users: user_id has no foreign key, so a token whose user
// was deleted is neither listed nor found.

// APITokenNameMaxChars is the api_tokens_name_limits bound.
const APITokenNameMaxChars = 100

// ErrAPITokenInvalid: a name or hash the table's checks would refuse.
var ErrAPITokenInvalid = errors.New("invalid api token")

// APIToken is one row of api_tokens, with the name of its user. The hash is
// never part of it.
type APIToken struct {
	ID         int64      `json:"id"`
	UserID     int64      `json:"user_id"`
	Username   string     `json:"username"`
	Name       string     `json:"name"`
	Scope      string     `json:"scope"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	// UserDisabled is set by GetAPITokenByHash: the token's user is disabled.
	UserDisabled bool `json:"-"`
}

// ValidAPITokenName checks a trimmed name against api_tokens_name_limits and
// refuses control characters, so a name shows as one plain line.
func ValidAPITokenName(name string) error {
	switch {
	case name == "":
		return fmt.Errorf("%w: name is required", ErrAPITokenInvalid)
	case !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0:
		return fmt.Errorf("%w: name contains a control character", ErrAPITokenInvalid)
	case utf8.RuneCountInString(name) > APITokenNameMaxChars:
		return fmt.Errorf("%w: name is longer than %d characters", ErrAPITokenInvalid, APITokenNameMaxChars)
	}
	return nil
}

const apiTokenCols = `t.id, t.user_id, u.username, t.name, t.scope, t.created_at, t.last_used_at`

// CreateAPIToken records a token for an enabled user (ErrUserDisabled
// otherwise). hash is the hex SHA-256 of the token; scope is checked by the
// caller and by api_tokens_scope_known.
func (d *DB) CreateAPIToken(userID int64, name, scope, hash string) (*APIToken, error) {
	name = strings.TrimSpace(name)
	if err := ValidAPITokenName(name); err != nil {
		return nil, err
	}
	var t APIToken
	err := d.QueryRow(`WITH ins AS (
  INSERT INTO api_tokens (user_id, name, scope, token_hash)
  SELECT id, $2, $3, $4 FROM users WHERE id=$1 AND disabled_at IS NULL
  RETURNING id, user_id, name, scope, created_at, last_used_at
)
SELECT t.id, t.user_id, u.username, t.name, t.scope, t.created_at, t.last_used_at
FROM ins t JOIN users u ON u.id = t.user_id`, userID, name, scope, hash).Scan(
		&t.ID, &t.UserID, &t.Username, &t.Name, &t.Scope, &t.CreatedAt, &t.LastUsedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserDisabled
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// ListAPITokens returns every token, newest first.
func (d *DB) ListAPITokens() ([]APIToken, error) {
	rows, err := d.Query(`SELECT ` + apiTokenCols + `
FROM api_tokens t JOIN users u ON u.id = t.user_id
ORDER BY t.created_at DESC, t.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIToken{}
	for rows.Next() {
		var t APIToken
		if err := rows.Scan(&t.ID, &t.UserID, &t.Username, &t.Name, &t.Scope, &t.CreatedAt, &t.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetAPITokenByHash returns the token whose hash is hash, with its user's
// name and disabled state, or nil when there is none.
func (d *DB) GetAPITokenByHash(hash string) (*APIToken, error) {
	var t APIToken
	err := d.QueryRow(`SELECT `+apiTokenCols+`, u.disabled_at IS NOT NULL
FROM api_tokens t JOIN users u ON u.id = t.user_id
WHERE t.token_hash=$1`, hash).Scan(
		&t.ID, &t.UserID, &t.Username, &t.Name, &t.Scope, &t.CreatedAt, &t.LastUsedAt, &t.UserDisabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// TouchAPIToken sets last_used_at to now. ok is false when the token is gone.
func (d *DB) TouchAPIToken(id int64) (ok bool, err error) {
	res, err := d.Exec(`UPDATE api_tokens SET last_used_at=now() WHERE id=$1`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeleteAPIToken revokes a token by deleting its row. ok is false when there
// was none.
func (d *DB) DeleteAPIToken(id int64) (ok bool, err error) {
	res, err := d.Exec(`DELETE FROM api_tokens WHERE id=$1`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
