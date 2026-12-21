package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"mahoujin/server/internal/model"
)

var ErrDefinitionRequired = errors.New("请重新上报完整管线定义")

type publisherKey struct{ resource, name string }

// Only explicit heartbeat declarations can withdraw a publication. Never
// infer withdrawals from the ephemeral nodes table or a failed request.
func syncPublications(ctx context.Context, tx *sql.Tx, beat *model.ClientHeartbeat, now time.Time, warnings *[]string) error {
	rows, err := tx.QueryContext(ctx, "SELECT resource_id,name,digest,discovered FROM pipeline_publishers WHERE client_id=?", beat.ClientID)
	if err != nil {
		return err
	}
	defer rows.Close()
	previous := map[publisherKey]string{}
	for rows.Next() {
		var key publisherKey
		var digest string
		var discovered bool
		if err := rows.Scan(&key.resource, &key.name, &digest, &discovered); err != nil {
			return err
		}
		if discovered && slices.ContainsFunc(beat.Resources, func(r model.ClientResource) bool {
			return r.ID == key.resource && r.AutoPipelines && !slices.ContainsFunc(r.Publications, func(p model.Publication) bool { return p.Name == key.name })
		}) {
			continue
		}
		if discovered {
			digest = ""
		}
		previous[key] = digest
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// A resource still serving the accepted version takes precedence over
	// another resource in this heartbeat, irrespective of their order.
	selected := map[string]string{}
	for _, r := range beat.Resources {
		for _, pub := range r.Publications {
			if previous[publisherKey{r.ID, pub.Name}] == pub.Digest {
				selected[pub.Name] = pub.Digest
			}
		}
	}
	for i := range beat.Resources {
		r := &beat.Resources[i]
		for _, pub := range r.Publications {
			key := publisherKey{r.ID, pub.Name}
			conflict := selected[pub.Name] != "" && selected[pub.Name] != pub.Digest
			if !conflict && previous[key] != pub.Digest {
				if pub.Definition == nil {
					return ErrDefinitionRequired
				}
				status, err := publish(ctx, tx, beat.ClientID, r.ID, pub, false, now)
				if err != nil {
					return err
				}
				conflict = status == "conflict"
			}
			if conflict {
				r.Conflicts = append(r.Conflicts, pub.Name)
				*warnings = append(*warnings, fmt.Sprintf("资源 %s 发布管线 %s 冲突，保留现有定义，该资源不参与此管线派单", r.ID, pub.Name))
				continue
			}
			selected[pub.Name] = pub.Digest
			r.Pipelines = append(r.Pipelines, pub.Name)
			delete(previous, key)
		}
		// Do not echo workflow payloads in monitoring or heartbeat responses.
		r.Publications = nil
	}
	return withdraw(ctx, tx, beat.ClientID, previous)
}

func withdraw(ctx context.Context, tx *sql.Tx, client string, previous map[publisherKey]string) error {
	for key := range previous {
		if _, err := tx.ExecContext(ctx, "DELETE FROM pipeline_publishers WHERE client_id=? AND resource_id=? AND name=?",
			client, key.resource, key.name); err != nil {
			return err
		}
		// Jobs reference immutable pipeline_revisions, not this catalog row.
		if _, err := tx.ExecContext(ctx, `DELETE FROM pipelines WHERE name=?
AND NOT EXISTS (SELECT 1 FROM pipeline_publishers WHERE name=pipelines.name)`, key.name); err != nil {
			return err
		}
	}
	return nil
}

func publish(ctx context.Context, tx *sql.Tx, client, resource string, pub model.Publication, discovered bool, now time.Time) (string, error) {
	p, digest := pub.Definition, pub.Digest
	status := "existing"
	var current string
	var other bool
	// A heartbeat replaces all file declarations of this Client together.
	// Discovery refreshes one resource at a time and must respect its peers.
	err := tx.QueryRowContext(ctx, `SELECT digest,
EXISTS(SELECT 1 FROM pipeline_publishers WHERE name=? AND
    (client_id<>? OR (resource_id<>? AND (discovered=1 OR ?=1))))
FROM pipeline_publishers WHERE name=? LIMIT 1`, p.Name, client, resource, discovered, p.Name).Scan(&current, &other)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if other && current != digest {
		return "conflict", nil
	}
	if current != digest {
		if current == "" {
			status = "imported"
		} else {
			status = "updated"
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO pipelines
(name,kind,provider,description,config_json,input_schema,outputs_json,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(name) DO UPDATE SET kind=excluded.kind,provider=excluded.provider,
description=excluded.description,config_json=excluded.config_json,input_schema=excluded.input_schema,
outputs_json=excluded.outputs_json,updated_at=excluded.updated_at`, p.Name, p.Kind, p.Provider, p.Description,
			string(p.Config), encode(p.InputSchema), encode(p.Outputs), formatTime(now), formatTime(now))
		if err != nil {
			return "", err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO pipeline_publishers(client_id,resource_id,name,digest,revision,discovered)
VALUES(?,?,?,?,?,?) ON CONFLICT(client_id,resource_id,name) DO UPDATE SET digest=excluded.digest,revision=excluded.revision,discovered=excluded.discovered`,
		client, resource, p.Name, digest, p.Revision(), discovered)
	return status, err
}

// Conflicts are diagnostic only. They never count as a publisher or keep a
// withdrawn pipeline alive. File declarations and scans refresh independently.
func replaceConflicts(ctx context.Context, tx *sql.Tx, nodeID string, discovered bool, names []string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM pipeline_conflicts WHERE node_id=? AND discovered=?", nodeID, discovered); err != nil {
		return err
	}
	for _, name := range names {
		if _, err := tx.ExecContext(ctx, `INSERT INTO pipeline_conflicts(node_id,discovered,name)
SELECT ?,?,name FROM pipelines WHERE name=?`, nodeID, discovered, name); err != nil {
			return err
		}
	}
	return nil
}
