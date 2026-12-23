package store

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"mahoujin/server/internal/model"
)

func TestAccountCredentialsSurviveRestartWithoutStoringPlaintext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	user, token, err := s.CreateUser(ctx, "Alice", "user", nil)
	if err != nil {
		t.Fatal(err)
	}
	var stored []byte
	if err := s.db.QueryRow("SELECT token_hash FROM api_tokens WHERE user_id=?", user.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(token))
	if !bytes.Equal(stored, hash[:]) {
		t.Fatal("expected the token digest in SQLite")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.AuthenticateUser(ctx, token)
	if err != nil || got.ID != user.ID || got.LastActiveAt == nil {
		t.Fatalf("unexpected identity after restart: %+v, %v", got, err)
	}
	if _, err := s.IssueToken(ctx, AdminID, "forbidden", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cannot issue a personal token for the built-in admin: %v", err)
	}
	if err := s.DeleteUser(ctx, AdminID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cannot delete the built-in admin: %v", err)
	}
	users, err := s.ListUsers(ctx)
	if err != nil || len(users) != 2 {
		t.Fatalf("unexpected users on second open: %+v, %v", users, err)
	}
}

func TestAccountDeactivationCancelsOnlyOwnedQueuedJobs(t *testing.T) {
	ctx := t.Context()
	s, err := Open(filepath.Join(t.TempDir(), "accounts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	user, token, err := s.CreateUser(ctx, "Alice", "user", nil)
	if err != nil {
		t.Fatal(err)
	}
	pipeline := model.Pipeline{Name: "text", Kind: "image", Provider: "comfyui", Config: []byte(`{}`)}
	enqueue := func(id, owner string, status model.JobStatus) error {
		now := time.Now()
		_, _, err := s.Enqueue(ctx, model.Job{
			ID: id, OwnerID: owner, IdempotencyKey: id, Status: status,
			Input: []byte(`{}`), Pipeline: pipeline.Name, Kind: pipeline.Kind,
			Provider: pipeline.Provider, CreatedAt: now, UpdatedAt: now, MaxAttempts: 1,
		}, pipeline)
		return err
	}
	if err := enqueue("queued", user.ID, model.JobQueued); err != nil {
		t.Fatal(err)
	}
	if err := enqueue("running", user.ID, model.JobRunning); err != nil {
		t.Fatal(err)
	}
	if err := enqueue("other", AdminID, model.JobQueued); err != nil {
		t.Fatal(err)
	}
	disabled := false
	got, err := s.UpdateUser(ctx, user.ID, UserPatch{Enabled: &disabled})
	if err != nil || got.Enabled || got.JobCount != 2 {
		t.Fatalf("disabled account: %+v, %v", got, err)
	}
	if err := enqueue("late", user.ID, model.JobQueued); !errors.Is(err, ErrNotFound) {
		t.Fatalf("job accepted after disabling user: %v", err)
	}
	for id, status := range map[string]model.JobStatus{"queued": model.JobCancelled, "running": model.JobRunning, "other": model.JobQueued} {
		j, err := s.GetJob(ctx, id)
		if err != nil || j.Status != status || (id == "queued" && j.FinishedAt == nil) {
			t.Fatalf("job %s after disabling user: %+v, %v", id, j, err)
		}
	}
	enabled := true
	if _, err := s.UpdateUser(ctx, user.ID, UserPatch{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	if err := enqueue("new", user.ID, model.JobQueued); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(ctx, user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateUser(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted account still authenticated: %v", err)
	}
	if _, err := s.IssueToken(ctx, user.ID, "forbidden", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("issued token after soft deletion: %v", err)
	}
	if j, err := s.GetJob(ctx, "new"); err != nil || j.Status != model.JobCancelled || j.OwnerID != user.ID {
		t.Fatalf("expected preserved, cancelled job: %+v, %v", j, err)
	}
	replacement, _, err := s.CreateUser(ctx, user.Username, "user", nil)
	if err != nil || replacement.ID == user.ID {
		t.Fatalf("name reuse must allocate a new identity: %+v, %v", replacement, err)
	}
	if jobs, err := s.ListUserJobs(ctx, "", 10, replacement, false); err != nil || len(jobs) != 0 {
		t.Fatalf("reused username inherited previous history: %v", err)
	}
}
