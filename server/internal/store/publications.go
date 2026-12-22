package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"mahoujin/server/internal/model"
)

var ErrDefinitionRequired = errors.New("中心目录缺少管线定义")

type publisherKey struct{ resource, name string }

// Only the Server projection of an acknowledged assignment creates routes.
func syncPublications(ctx context.Context, tx *sql.Tx, beat *model.ClientHeartbeat, now time.Time, warnings *[]string) error {
	rows, err := tx.QueryContext(ctx, "SELECT resource_id,name,digest FROM pipeline_routes WHERE client_id=?", beat.ClientID)
	if err != nil {
		return err
	}
	defer rows.Close()
	previous := map[publisherKey]string{}
	for rows.Next() {
		var key publisherKey
		var digest string
		if err := rows.Scan(&key.resource, &key.name, &digest); err != nil {
			return err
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
				status, err := publish(ctx, tx, beat.ClientID, r.ID, pub, now)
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
		if _, err := tx.ExecContext(ctx, "DELETE FROM pipeline_routes WHERE client_id=? AND resource_id=? AND name=?",
			client, key.resource, key.name); err != nil {
			return err
		}
		// Jobs reference immutable pipeline_revisions, not this catalog row.
		if _, err := tx.ExecContext(ctx, `DELETE FROM pipelines WHERE name=?
AND NOT EXISTS (SELECT 1 FROM pipeline_routes WHERE name=pipelines.name)`, key.name); err != nil {
			return err
		}
	}
	return nil
}

func publish(ctx context.Context, tx *sql.Tx, client, resource string, pub model.Publication, now time.Time) (string, error) {
	p, digest := pub.Definition, pub.Digest
	status := "existing"
	var current string
	var other bool
	// Other active routes for the same name must agree on its definition.
	err := tx.QueryRowContext(ctx, `SELECT digest,
EXISTS(SELECT 1 FROM pipeline_routes WHERE name=? AND client_id<>?)
FROM pipeline_routes WHERE name=? LIMIT 1`, p.Name, client, p.Name).Scan(&current, &other)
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
(name,alias,kind,provider,description,config_json,input_schema,outputs_json,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT(name) DO UPDATE SET alias=excluded.alias,kind=excluded.kind,provider=excluded.provider,
description=excluded.description,config_json=excluded.config_json,input_schema=excluded.input_schema,
outputs_json=excluded.outputs_json,updated_at=excluded.updated_at`, p.Name, p.Alias, p.Kind, p.Provider, p.Description,
			string(p.Config), encode(p.InputSchema), encode(p.Outputs), formatTime(now), formatTime(now))
		if err != nil {
			return "", err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO pipeline_routes(client_id,resource_id,name,digest,revision)
VALUES(?,?,?,?,?) ON CONFLICT(client_id,resource_id,name) DO UPDATE SET digest=excluded.digest,revision=excluded.revision`,
		client, resource, p.Name, digest, p.Revision())
	return status, err
}

// Conflicts are diagnostic only. They never count as a publisher or keep a
// withdrawn pipeline alive.
func replaceConflicts(ctx context.Context, tx *sql.Tx, nodeID string, names []string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM pipeline_conflicts WHERE node_id=?", nodeID); err != nil {
		return err
	}
	for _, name := range names {
		if _, err := tx.ExecContext(ctx, `INSERT INTO pipeline_conflicts(node_id,name)
SELECT ?,name FROM pipelines WHERE name=?`, nodeID, name); err != nil {
			return err
		}
	}
	return nil
}
