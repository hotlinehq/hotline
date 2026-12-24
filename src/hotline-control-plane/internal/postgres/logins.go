package postgres

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"hotline-control-plane/internal/accounts"
)

func (s *Store) AddServerAdmin(ctx context.Context, admin accounts.User, passwordHash string) error {
	// Of two made at the same moment, the index that allows one server admin
	// refuses the second.
	made, err := s.pool.Exec(ctx, `
		INSERT INTO users (id, email, created_at, password_hash, server_admin)
		SELECT $1, $2, $3, $4, true WHERE NOT EXISTS (SELECT FROM users WHERE server_admin)`,
		admin.ID, admin.Email, admin.CreatedAt, passwordHash)
	if err == nil && made.RowsAffected() == 0 {
		return accounts.ErrServerAdminExists
	}
	return inOurWords(err)
}

func (s *Store) PasswordHash(ctx context.Context, email string) (accounts.User, string, error) {
	var user accounts.User
	var hash string
	err := s.pool.QueryRow(ctx, "SELECT id, email, created_at, server_admin, coalesce(password_hash, '') FROM users WHERE email = $1", email).
		Scan(&user.ID, &user.Email, &user.CreatedAt, &user.ServerAdmin, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return accounts.User{}, "", accounts.ErrNotFound
	}
	user.CreatedAt = user.CreatedAt.UTC()
	return user, hash, err
}

func (s *Store) UserByGoogle(ctx context.Context, google string) (accounts.User, error) {
	return userOf(s.pool.QueryRow(ctx, "SELECT id, email, created_at, server_admin FROM users WHERE google_id = $1", google))
}

func (s *Store) ConnectGoogle(ctx context.Context, user uuid.UUID, google string) error {
	return s.together(ctx, func(tx pgx.Tx) error {
		var password string
		err := tx.QueryRow(ctx, "SELECT coalesce(password_hash, '') FROM users WHERE id = $1 AND coalesce(google_id, $2) = $2 FOR UPDATE", user, google).Scan(&password)
		if errors.Is(err, pgx.ErrNoRows) {
			return accounts.ErrOtherGoogle
		}
		return do(ctx, tx, err,
			statement{"UPDATE users SET google_id = $2, password_hash = NULL WHERE id = $1", []any{user, google}},
			statement{"DELETE FROM password_links WHERE user_id = $1", []any{user}},
			statement{"DELETE FROM sessions WHERE user_id = $1 AND $2 <> ''", []any{user, password}})
	})
}

func (s *Store) CountLogin(ctx context.Context, key accounts.Hash, now, windowStart time.Time) (int, error) {
	var count int
	err := s.pool.QueryRow(ctx, `
		INSERT INTO login_counts AS kept (key_hash, count, began_at) VALUES ($1, 1, $2)
		ON CONFLICT (key_hash) DO UPDATE SET
			count = CASE WHEN kept.began_at > $3 THEN kept.count + 1 ELSE 1 END,
			began_at = CASE WHEN kept.began_at > $3 THEN kept.began_at ELSE excluded.began_at END
		RETURNING count`, key[:], now, windowStart).Scan(&count)
	return count, err
}

func (s *Store) UncountLogin(ctx context.Context, keys ...accounts.Hash) error {
	// One statement for each, so that no two calls wait for each other.
	for _, key := range keys {
		if _, err := s.pool.Exec(ctx, "UPDATE login_counts SET count = count - 1 WHERE key_hash = $1 AND count > 0", key[:]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DeleteLoginCounts(ctx context.Context, windowStart time.Time) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM login_counts WHERE began_at <= $1", windowStart)
	return err
}

func (s *Store) AddSession(ctx context.Context, session accounts.Session, passwordHash string) error {
	// It waits for a new password that is being set, and then sees it.
	made, err := s.pool.Exec(ctx, `
		INSERT INTO sessions (id, user_id, created_at, used_at, token_hash, previous_token_hash, replaced_at)
		SELECT $1, id, $3, $4, $5, $6, $7 FROM users WHERE id = $2 AND coalesce(password_hash, '') = $8 FOR KEY SHARE`,
		session.Caller.Session, session.Caller.User, session.CreatedAt, session.UsedAt, session.Token[:], session.PreviousToken[:], session.ReplacedAt, passwordHash)
	if err == nil && made.RowsAffected() == 0 {
		return accounts.ErrLogin
	}
	return err
}

func (s *Store) Session(ctx context.Context, id uuid.UUID) (accounts.Session, error) {
	session := accounts.Session{Caller: accounts.Caller{Session: id}}
	var organization *uuid.UUID
	var token, previous []byte
	err := s.pool.QueryRow(ctx, `
		SELECT users.id, users.server_admin AND sessions.organization_id IS NULL, sessions.organization_id, sessions.created_at, sessions.used_at,
			sessions.token_hash, sessions.previous_token_hash, sessions.replaced_at
		FROM sessions JOIN users ON users.id = sessions.user_id
		WHERE sessions.id = $1`, id).
		Scan(&session.Caller.User, &session.Caller.ServerAdmin, &organization, &session.CreatedAt, &session.UsedAt,
			&token, &previous, &session.ReplacedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return accounts.Session{}, accounts.ErrNoSession
	}
	if organization != nil {
		session.Caller.Organization = *organization
	}
	copy(session.Token[:], token)
	copy(session.PreviousToken[:], previous)
	for _, at := range []*time.Time{&session.CreatedAt, &session.UsedAt, session.ReplacedAt} {
		if at != nil {
			*at = at.UTC()
		}
	}
	return session, err
}

func (s *Store) UpdateSession(ctx context.Context, session accounts.Session, was accounts.Hash) (bool, error) {
	written, err := s.pool.Exec(ctx, `
		UPDATE sessions SET used_at = $3, token_hash = $4, previous_token_hash = $5, replaced_at = $6
		WHERE id = $1 AND token_hash = $2`,
		session.Caller.Session, was[:], session.UsedAt, session.Token[:], session.PreviousToken[:], session.ReplacedAt)
	return written.RowsAffected() == 1, err
}

func (s *Store) DeleteSession(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM sessions WHERE id = $1", id)
	return err
}

func (s *Store) DeleteEndedSessions(ctx context.Context, madeBy, usedBy time.Time) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM sessions WHERE created_at <= $1 OR used_at <= $2", madeBy, usedBy)
	return err
}

func (s *Store) SessionKeys(ctx context.Context) ([]accounts.SessionKey, error) {
	// A query that fails says so when its rows are read.
	rows, _ := s.pool.Query(ctx, "SELECT signs_from, key FROM session_keys")
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (accounts.SessionKey, error) {
		var key accounts.SessionKey
		var secret []byte
		err := row.Scan(&key.From, &secret)
		key.From = key.From.UTC()
		copy(key.Key[:], secret)
		return key, err
	})
}

func (s *Store) AddSessionKey(ctx context.Context, key accounts.SessionKey) error {
	_, err := s.pool.Exec(ctx, "INSERT INTO session_keys (signs_from, key) VALUES ($1, $2) ON CONFLICT DO NOTHING", key.From, key.Key[:])
	return err
}

func (s *Store) DeleteSessionKeys(ctx context.Context, before time.Time) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM session_keys WHERE signs_from < $1", before)
	return err
}
