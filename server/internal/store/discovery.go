package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"mahoujin/server/internal/model"
)

var ErrNodeChanged = errors.New("node configuration changed during discovery")

// The Client owns every definition, including the name. Commit the returned
// publications and the resource's accepted set in the same transaction.
func (s *Store) SyncDiscoveredPipelines(ctx context.Context, node model.Node, discovery *model.NodeDiscovery) (map[string]int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var current bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM nodes WHERE id=? AND client_id=? AND resource_id=?
 AND provider=? AND binding=? AND base_url=? AND host_id=? AND auto_pipelines=1)`,
		node.ID, node.ClientID, node.ResourceID, node.Provider, node.Binding, node.BaseURL, node.HostID).Scan(&current)
	if err != nil {
		return nil, err
	}
	if !current {
		return nil, ErrNodeChanged
	}
	previous := map[publisherKey]string{}
	if discovery.WorkflowsComplete {
		rows, err := tx.QueryContext(ctx, "SELECT name FROM pipeline_publishers WHERE client_id=? AND resource_id=? AND discovered=1", node.ClientID, node.ResourceID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return nil, err
			}
			previous[publisherKey{node.ResourceID, name}] = ""
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	now := time.Now()
	accepted := []string{}
	var conflicts []string
	counts := map[string]int{}
	for i := range discovery.Workflows {
		w := &discovery.Workflows[i]
		if !w.Executable {
			continue
		}
		if slices.Contains(accepted, w.Pipeline) {
			return nil, fmt.Errorf("Client 重复发布管线 %s", w.Pipeline)
		}
		pub, err := w.Publication(node.Provider)
		if err != nil {
			return nil, err
		}
		status, err := publish(ctx, tx, node.ClientID, node.ResourceID, pub, true, now)
		if err != nil {
			return nil, err
		}
		w.ImportStatus = status
		counts[status]++
		if status == "conflict" {
			conflicts = append(conflicts, w.Pipeline)
			w.Message = "同名管线内容冲突，保留已发布版本"
			discovery.Warnings = append(discovery.Warnings, w.Pipeline+" "+w.Message)
			continue
		}
		delete(previous, publisherKey{node.ResourceID, w.Pipeline})
		accepted = append(accepted, w.Pipeline)
	}
	if err := withdraw(ctx, tx, node.ClientID, previous); err != nil {
		return nil, err
	}
	if err := replaceConflicts(ctx, tx, node.ID, true, conflicts); err != nil {
		return nil, err
	}
	slices.Sort(accepted)
	timestamp := formatTime(now)
	_, err = tx.ExecContext(ctx, `UPDATE nodes SET discovered_pipelines_json=?,last_discovery_attempt_at=?,last_discovered_at=?,
 discovery_error='',updated_at=? WHERE id=?`, encode(accepted), timestamp, timestamp, timestamp, node.ID)
	if err != nil {
		return nil, err
	}
	return counts, tx.Commit()
}
