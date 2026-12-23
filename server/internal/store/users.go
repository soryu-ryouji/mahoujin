package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"

	"mahoujin/server/internal/ids"
)

// AdminID is reserved for the server operator. The server verifies its
// credential separately, so UI operations cannot replace or revoke it.
const AdminID = "admin"

type User struct {
	ID           string     `json:"id"`
	Username     string     `json:"username"`
	Role         string     `json:"role"`
	Enabled      bool       `json:"enabled"`
	ExpiresAt    *time.Time `json:"expiresAt"`
	CreatedAt    time.Time  `json:"createdAt"`
	LastActiveAt *time.Time `json:"lastActiveAt"`
	JobCount     int        `json:"jobCount"`
}

type UserToken struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

func ensureUsers(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    username TEXT NOT NULL COLLATE NOCASE,
    role TEXT NOT NULL CHECK(role IN ('user','admin')),
    enabled INTEGER NOT NULL DEFAULT 1,
    expires_at TEXT,
    created_at TEXT NOT NULL,
    last_active_at TEXT,
    deleted_at TEXT
);
CREATE UNIQUE INDEX IF NOT EXISTS users_active_name ON users(username) WHERE deleted_at IS NULL;
CREATE TABLE IF NOT EXISTS api_tokens (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) CHECK(user_id <> 'admin'),
    token_hash BLOB NOT NULL UNIQUE,
    name TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS api_tokens_user ON api_tokens(user_id);
INSERT INTO users(id,username,role,created_at) VALUES(?, 'admin', 'admin', ?)
    ON CONFLICT(id) DO NOTHING;`, AdminID, formatTime(time.Now()))
	return err
}

const userColumns = `u.id,u.username,u.role,u.enabled,u.expires_at,u.created_at,u.last_active_at`
const selectUsers = `SELECT ` + userColumns + `,
    (SELECT COUNT(*) FROM jobs WHERE owner_id=u.id) FROM users u WHERE u.deleted_at IS NULL`

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var user User
	var created string
	var expires, lastActive sql.NullString
	err := row.Scan(&user.ID, &user.Username, &user.Role, &user.Enabled,
		&expires, &created, &lastActive, &user.JobCount)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	user.CreatedAt = parseTime(created)
	user.ExpiresAt = parseNullableTime(expires)
	user.LastActiveAt = parseNullableTime(lastActive)
	return user, nil
}

func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, selectUsers+` ORDER BY u.created_at, u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []User{}
	for rows.Next() {
		user, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

func (s *Store) GetUser(ctx context.Context, id string) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx, selectUsers+` AND u.id=?`, id))
}

func (s *Store) BuiltinAdmin(ctx context.Context) (User, error) {
	return s.authenticate(ctx, "u.id=?", AdminID)
}

func (s *Store) AuthenticateUser(ctx context.Context, token string) (User, error) {
	hash := sha256.Sum256([]byte(token))
	return s.authenticate(ctx, "u.id=(SELECT user_id FROM api_tokens WHERE token_hash=?)", hash[:])
}

func (s *Store) authenticate(ctx context.Context, condition string, key any) (User, error) {
	// Keep per-request lookups independent of the number of jobs. Only
	// GetUser and ListUsers (used for display) need an accurate job count.
	user, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+`,0 FROM users u
WHERE u.enabled=1 AND u.deleted_at IS NULL AND `+condition, key))
	if err != nil {
		return User{}, err
	}
	now := time.Now().UTC()
	if user.ExpiresAt != nil && !now.Before(*user.ExpiresAt) {
		return User{}, ErrNotFound
	}
	// Polling the queue and fetching thumbnails should not require a write
	// transaction for each request.
	if user.LastActiveAt == nil || now.Sub(*user.LastActiveAt) >= time.Minute {
		if _, err := s.db.ExecContext(ctx, "UPDATE users SET last_active_at=? WHERE id=?", formatTime(now), user.ID); err != nil {
			return User{}, err
		}
		user.LastActiveAt = &now
	}
	return user, nil
}

func (s *Store) CreateUser(ctx context.Context, username, role string, expiresAt *time.Time) (User, string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, "", err
	}
	defer tx.Rollback()
	user := User{
		ID: ids.New("user"), Username: username, Role: role, Enabled: true,
		ExpiresAt: expiresAt, CreatedAt: time.Now().UTC(),
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO users(id,username,role,expires_at,created_at)
VALUES(?,?,?,?,?)`, user.ID, username, role, nullableTime(expiresAt), formatTime(user.CreatedAt)); err != nil {
		return User{}, "", err
	}
	token, err := insertToken(ctx, tx, user.ID, "初始 Token")
	if err != nil {
		return User{}, "", err
	}
	if err := tx.Commit(); err != nil {
		return User{}, "", err
	}
	return user, token, nil
}

type UserPatch struct {
	Username  *string
	Role      *string
	Enabled   *bool
	SetExpiry bool // distinguishes a cleared expiry from an unchanged expiry
	ExpiresAt *time.Time
}

func (s *Store) UpdateUser(ctx context.Context, id string, patch UserPatch) (User, error) {
	return s.changeUser(ctx, id, patch, false)
}

func (s *Store) DeleteUser(ctx context.Context, id string) error {
	disabled := false
	_, err := s.changeUser(ctx, id, UserPatch{Enabled: &disabled}, true)
	return err
}

func (s *Store) changeUser(ctx context.Context, id string, patch UserPatch, remove bool) (User, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	now := formatTime(time.Now())
	result, err := tx.ExecContext(ctx, `UPDATE users SET username=COALESCE(?,username),
role=COALESCE(?,role), enabled=COALESCE(?,enabled),
expires_at=CASE WHEN ? THEN ? ELSE expires_at END,
deleted_at=CASE WHEN ? THEN ? END
WHERE id=? AND id<>? AND deleted_at IS NULL`, patch.Username, patch.Role, patch.Enabled,
		patch.SetExpiry, nullableTime(patch.ExpiresAt), remove, now, id, AdminID)
	if err != nil {
		return User{}, err
	}
	if err := requireAffected(result); err != nil {
		return User{}, err
	}
	if patch.Enabled != nil && !*patch.Enabled {
		// Racing claims either already started and may finish normally, or
		// observe the cancelled status when this transaction commits.
		if _, err := tx.ExecContext(ctx, `UPDATE jobs SET status='cancelled',error='',updated_at=?,finished_at=?
WHERE owner_id=? AND status='queued'`, now, now, id); err != nil {
			return User{}, err
		}
	}
	var user User
	if remove {
		_, err = tx.ExecContext(ctx, "DELETE FROM api_tokens WHERE user_id=?", id)
	} else {
		user, err = scanUser(tx.QueryRowContext(ctx, selectUsers+` AND u.id=?`, id))
	}
	if err != nil {
		return User{}, err
	}
	return user, tx.Commit()
}

func insertToken(ctx context.Context, tx *sql.Tx, userID, name string) (string, error) {
	token := ids.New("mj")
	hash := sha256.Sum256([]byte(token))
	result, err := tx.ExecContext(ctx, `INSERT INTO api_tokens(id,user_id,token_hash,name,created_at)
SELECT ?,id,?,?,? FROM users WHERE id=? AND id<>? AND deleted_at IS NULL`,
		ids.New("key"), hash[:], name, formatTime(time.Now()), userID, AdminID)
	if err != nil {
		return "", err
	}
	if err := requireAffected(result); err != nil {
		return "", err
	}
	return token, nil
}

func (s *Store) IssueToken(ctx context.Context, userID, name string, reset bool) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if reset {
		if _, err := tx.ExecContext(ctx, "DELETE FROM api_tokens WHERE user_id=?", userID); err != nil {
			return "", err
		}
	}
	token, err := insertToken(ctx, tx, userID, name)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return token, nil
}

func (s *Store) ListTokens(ctx context.Context, userID string) ([]UserToken, error) {
	if _, err := s.GetUser(ctx, userID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id,name,created_at FROM api_tokens WHERE user_id=? ORDER BY created_at", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []UserToken{}
	for rows.Next() {
		var item UserToken
		var created string
		if err := rows.Scan(&item.ID, &item.Name, &created); err != nil {
			return nil, err
		}
		item.CreatedAt = parseTime(created)
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) RevokeToken(ctx context.Context, userID, tokenID string) error {
	result, err := s.db.ExecContext(ctx, "DELETE FROM api_tokens WHERE user_id=? AND id=?", userID, tokenID)
	if err != nil {
		return err
	}
	return requireAffected(result)
}
