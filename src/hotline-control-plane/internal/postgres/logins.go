package postgres

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"hotline-control-plane/internal/accounts"
)

func (s *Store) KeepSetupCode(ctx context.Context, code accounts.Hash, end time.Time) error {
	kept, err := s.pool.Exec(ctx, `
		INSERT INTO setup_code (code_hash, ends_at)
		SELECT $1, $2 WHERE NOT EXISTS (SELECT FROM users WHERE server_admin)
		ON CONFLICT (one_row) DO UPDATE SET code_hash = excluded.code_hash, ends_at = excluded.ends_at`, code[:], end)
	if err == nil && kept.RowsAffected() == 0 {
		return accounts.ErrServerAdminExists
	}
	return err
}

func (s *Store) CheckSetupCode(ctx context.Context, code accounts.Hash, now time.Time) error {
	var exists, right bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT FROM users WHERE server_admin),
			EXISTS (SELECT FROM setup_code WHERE code_hash = $1 AND ends_at > $2)`, code[:], now).Scan(&exists, &right)
	switch {
	case err != nil:
		return err
	case exists:
		return accounts.ErrServerAdminExists
	case !right:
		return accounts.ErrSetupCode
	}
	return nil
}

func (s *Store) AddServerAdmin(ctx context.Context, user accounts.User, passwordHash string, code accounts.Hash) error {
	if err := s.CheckSetupCode(ctx, code, user.CreatedAt); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// The index that allows one server admin settles which of two calls
		// with the code at the same moment comes first.
		_, err := tx.Exec(ctx, "INSERT INTO users (id, email, created_at, password_hash, server_admin) VALUES ($1, $2, $3, $4, true)",
			user.ID, user.Email, user.CreatedAt, passwordHash)
		if err == nil {
			_, err = tx.Exec(ctx, "DELETE FROM setup_code")
		}
		return inOurWords(err)
	})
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

func (s *Store) AddSession(ctx context.Context, session accounts.Session) error {
	return s.add(ctx, `
		INSERT INTO sessions (id, user_id, created_at, used_at, token_hash, token_at, token_used_at, previous_token_hash, replaced_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		session.ID, session.User.ID, session.CreatedAt, session.UsedAt, session.Token[:], session.TokenAt, session.TokenUsedAt, session.PreviousToken[:], session.ReplacedAt)
}

func (s *Store) SessionByToken(ctx context.Context, token accounts.Hash) (accounts.Session, error) {
	var session accounts.Session
	var kept, previous []byte
	err := s.pool.QueryRow(ctx, `
		SELECT sessions.id, users.id, users.email, users.created_at, users.server_admin, sessions.created_at,
			sessions.used_at, sessions.token_hash, sessions.token_at, sessions.token_used_at, sessions.previous_token_hash, sessions.replaced_at
		FROM sessions JOIN users ON users.id = sessions.user_id
		WHERE sessions.token_hash = $1 OR sessions.previous_token_hash = $1`, token[:]).
		Scan(&session.ID, &session.User.ID, &session.User.Email, &session.User.CreatedAt, &session.User.ServerAdmin, &session.CreatedAt,
			&session.UsedAt, &kept, &session.TokenAt, &session.TokenUsedAt, &previous, &session.ReplacedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return accounts.Session{}, accounts.ErrNoSession
	}
	copy(session.Token[:], kept)
	copy(session.PreviousToken[:], previous)
	for _, at := range []*time.Time{&session.User.CreatedAt, &session.CreatedAt, &session.UsedAt, &session.TokenAt, session.TokenUsedAt, session.ReplacedAt} {
		if at != nil {
			*at = at.UTC()
		}
	}
	return session, err
}

func (s *Store) UpdateSession(ctx context.Context, session accounts.Session, was accounts.Hash) (bool, error) {
	written, err := s.pool.Exec(ctx, `
		UPDATE sessions SET used_at = $3, token_hash = $4, token_at = $5, token_used_at = $6, previous_token_hash = $7, replaced_at = $8
		WHERE id = $1 AND token_hash = $2`,
		session.ID, was[:], session.UsedAt, session.Token[:], session.TokenAt, session.TokenUsedAt, session.PreviousToken[:], session.ReplacedAt)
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
