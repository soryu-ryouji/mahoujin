package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mahoujin/server/internal/model"
)

func TestRetiredProviderUpgrade(t *testing.T) {
	for _, status := range []model.JobStatus{model.JobQueued, model.JobRunning, model.JobSucceeded} {
		t.Run(string(status), func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "legacy.db")
			legacy, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			node := model.Node{ID: "old", ClientID: "client", HostID: "gpu", Provider: model.ProviderYuE2,
				BaseURL: "http://localhost:8000", Enabled: true, Health: model.HealthOnline, Pipelines: []string{"custom"}, CreatedAt: now, UpdatedAt: now}
			if err := legacy.CreateNode(ctx, node); err != nil {
				t.Fatal(err)
			}
			job := model.Job{ID: "legacy-job", IdempotencyKey: "key", Pipeline: "custom", Kind: model.PipelineKindAudio,
				Provider: node.Provider, Input: []byte(`{}`), Status: model.JobQueued, MaxAttempts: 1, CreatedAt: now, UpdatedAt: now}
			if _, _, err := legacy.CreateJob(ctx, job); err != nil {
				t.Fatal(err)
			}
			remote := ""
			if status != model.JobQueued {
				if ok, err := legacy.ClaimJob(ctx, job.ID, node, job.Pipeline, now); err != nil || !ok {
					t.Fatalf("claim: %v %v", ok, err)
				}
				remote = "remote-id"
				if err := legacy.RecordSubmission(ctx, job.ID, remote, ""); err != nil {
					t.Fatal(err)
				}
			}
			if status.Terminal() {
				if err := legacy.FinishJob(ctx, job.ID, status, ""); err != nil {
					t.Fatal(err)
				}
			}
			if err := legacy.Close(); err != nil {
				t.Fatal(err)
			}
			upgraded, err := Open(path)
			if status.Terminal() {
				if err != nil {
					t.Fatal(err)
				}
				defer upgraded.Close()
				if _, err := upgraded.GetNode(ctx, node.ID); err != ErrNotFound {
					t.Fatalf("stale resource not removed: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), job.ID) {
				t.Fatalf("upgrade must stop before recovery: %v", err)
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var gotStatus model.JobStatus
			var gotRemote string
			if err := db.QueryRow(`SELECT status, remote_job_id FROM jobs WHERE id=? AND EXISTS (SELECT 1 FROM nodes WHERE id=?)`, job.ID, node.ID).Scan(&gotStatus, &gotRemote); err != nil || gotStatus != status || gotRemote != remote {
				t.Fatalf("upgrade modified pending work: %s %q %v", gotStatus, gotRemote, err)
			}
		})
	}
}
