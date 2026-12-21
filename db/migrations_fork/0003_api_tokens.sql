-- Operator-created API tokens with a scope (server/api_tokens.go,
-- server/perm/scope.go). Only the SHA-256 of a token is stored: the token
-- itself is shown once, when it is created. A token acts for its user and is
-- refused while that user is disabled; deleting the row revokes it.
--
-- user_id names a users row (upstream migration 0029) but has no foreign key:
-- the fork track also runs over databases where users does not exist yet
-- (tests that open a subset of upstream's migrations) and code that drops and
-- re-creates users. Every read joins users, so a token whose user is gone is
-- neither listed nor accepted. For the same reason the table is not in
-- schema.sql, which runs before the migrations.
CREATE TABLE IF NOT EXISTS api_tokens (
    id           BIGSERIAL PRIMARY KEY,
    user_id      BIGINT NOT NULL,
    name         TEXT NOT NULL
                 CONSTRAINT api_tokens_name_limits CHECK (name <> '' AND char_length(name) <= 100),
    scope        TEXT NOT NULL
                 CONSTRAINT api_tokens_scope_known CHECK (scope IN ('read', 'mcp', 'traffic:ingest')),
    token_hash   TEXT NOT NULL
                 CONSTRAINT api_tokens_hash_sha256 CHECK (token_hash ~ '^[0-9a-f]{64}$'),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at TIMESTAMPTZ,
    CONSTRAINT uq_api_tokens_hash UNIQUE (token_hash)
);

CREATE INDEX IF NOT EXISTS idx_api_tokens_user ON api_tokens (user_id);
