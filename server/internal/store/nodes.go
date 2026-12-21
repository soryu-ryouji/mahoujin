package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"mahoujin/contracts/provider"
	"mahoujin/server/internal/model"
)

var ErrNotFound = errors.New("not found")
var ErrHostBlocked = errors.New("host is blocked")
var ErrNodeBusy = errors.New("node has a running job")

const nodeColumns = `capability_json,capacity,
 (SELECT COUNT(*) FROM jobs WHERE jobs.node_id=nodes.id AND (jobs.status='running' OR jobs.slot_held=1)),id, name, provider, base_url, binding, host_id, client_id, resource_id, worker_url,
pipelines_json, discovered_pipelines_json, (SELECT json_group_array(name) FROM pipeline_conflicts WHERE node_id=nodes.id),
auto_pipelines, last_discovery_attempt_at, last_discovered_at, discovery_error, enabled,
EXISTS(SELECT 1 FROM host_blocks WHERE host_blocks.host_id = nodes.host_id), health,
status_message, last_checked_at, last_assigned_at, last_heartbeat_at, created_at, updated_at`

func scanNode(scanner interface{ Scan(...any) error }) (model.Node, error) {
	var node model.Node
	var capability, manualPipelines, discoveredPipelines, conflicts string
	var autoPipelines, enabled, blocked int
	var lastDiscoveryAttempt, lastDiscovered, lastChecked, lastAssigned, lastHeartbeat sql.NullString
	var createdAt, updatedAt string
	err := scanner.Scan(&capability, &node.Capacity, &node.InUse, &node.ID, &node.Name, &node.Provider, &node.BaseURL, &node.Binding, &node.HostID,
		&node.ClientID, &node.ResourceID, &node.WorkerURL, &manualPipelines, &discoveredPipelines, &conflicts, &autoPipelines,
		&lastDiscoveryAttempt, &lastDiscovered, &node.DiscoveryError, &enabled, &blocked, &node.Health,
		&node.StatusMessage, &lastChecked, &lastAssigned, &lastHeartbeat, &createdAt, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return node, ErrNotFound
	}
	if err != nil {
		return node, err
	}
	if err = json.Unmarshal([]byte(capability), &node.Capability); err != nil {
		return node, err
	}
	node.ManualPipelines, err = decodePipelines(manualPipelines)
	if err != nil {
		return node, fmt.Errorf("decode node manual pipelines: %w", err)
	}
	node.DiscoveredPipelines, err = decodePipelines(discoveredPipelines)
	if err != nil {
		return node, fmt.Errorf("decode node discovered pipelines: %w", err)
	}
	if err = json.Unmarshal([]byte(conflicts), &node.PublicationConflicts); err != nil {
		return node, err
	}
	node.AutoPipelines = autoPipelines != 0
	node.Pipelines = mergePipelines(node.ManualPipelines, node.DiscoveredPipelines, node.AutoPipelines)
	node.LastDiscoveryAttemptAt = parseNullableTime(lastDiscoveryAttempt)
	node.LastDiscoveredAt = parseNullableTime(lastDiscovered)
	node.Enabled = enabled != 0
	node.Blocked = blocked != 0
	node.LastCheckedAt = parseNullableTime(lastChecked)
	node.LastAssignedAt = parseNullableTime(lastAssigned)
	node.LastHeartbeatAt = parseNullableTime(lastHeartbeat)
	node.CreatedAt = parseTime(createdAt)
	node.UpdatedAt = parseTime(updatedAt)
	return node, nil
}

func decodePipelines(value string) ([]string, error) {
	pipelines := []string{}
	if strings.TrimSpace(value) == "" {
		return pipelines, nil
	}
	if err := json.Unmarshal([]byte(value), &pipelines); err != nil {
		return nil, err
	}
	if pipelines == nil {
		pipelines = []string{}
	}
	return pipelines, nil
}

// mergePipelines returns the schedulable set: manual declarations always
// count, auto-discovered pipelines only when the resource enabled discovery.
func mergePipelines(manual, discovered []string, auto bool) []string {
	merged := make([]string, 0, len(manual)+len(discovered))
	seen := make(map[string]bool, len(manual)+len(discovered))
	appendUnique := func(values []string) {
		for _, value := range values {
			if !seen[value] {
				seen[value] = true
				merged = append(merged, value)
			}
		}
	}
	appendUnique(manual)
	if auto {
		appendUnique(discovered)
	}
	return merged
}

// manualPipelines keeps test- and recovery-created nodes that only set the
// effective Pipelines field working without duplicating discovered entries.
func manualPipelines(node model.Node) []string {
	if node.ManualPipelines != nil {
		return node.ManualPipelines
	}
	return node.Pipelines
}

// NodeID derives a stable node identity from the reporting client and the
// resource ID declared in its configuration. A client restart keeps the same
// node ID; removing the resource removes the node.
func NodeID(clientID, resourceID string) string {
	digest := sha256.Sum256([]byte(clientID + "\x00" + resourceID))
	return "node_" + hex.EncodeToString(digest[:8])
}

// ResourceURL is the Client RPC address the server uses to reach a resource.
func ResourceURL(workerURL, resourceID string) string {
	return strings.TrimRight(workerURL, "/") + provider.Prefix + url.PathEscape(resourceID)
}

func (s *Store) ListNodes(ctx context.Context) ([]model.Node, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+nodeColumns+` FROM nodes ORDER BY host_id, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	nodes := []model.Node{}
	for rows.Next() {
		node, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, node)
	}
	return nodes, rows.Err()
}

func (s *Store) GetNode(ctx context.Context, id string) (model.Node, error) {
	return scanNode(s.db.QueryRowContext(ctx, `SELECT `+nodeColumns+` FROM nodes WHERE id = ?`, id))
}

func encodePipelines(pipelines []string) (string, error) {
	if pipelines == nil {
		pipelines = []string{}
	}
	encoded, err := json.Marshal(pipelines)
	return string(encoded), err
}

func (s *Store) CreateNode(ctx context.Context, node model.Node) error {
	manual, err := encodePipelines(manualPipelines(node))
	if err != nil {
		return err
	}
	discovered, err := encodePipelines(node.DiscoveredPipelines)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO nodes
(id, name, provider, base_url, binding, host_id, client_id, resource_id, worker_url,
pipelines_json, discovered_pipelines_json, auto_pipelines, last_discovery_attempt_at, last_discovered_at,
discovery_error, enabled, blocked, health, status_message, last_checked_at, last_assigned_at,
last_heartbeat_at, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		node.ID, node.Name, node.Provider, node.BaseURL, node.Binding, node.HostID, node.ClientID, node.ResourceID,
		node.WorkerURL, manual, discovered, node.AutoPipelines, nullableTime(node.LastDiscoveryAttemptAt),
		nullableTime(node.LastDiscoveredAt), node.DiscoveryError, node.Enabled, node.Blocked, node.Health,
		node.StatusMessage, nullableTime(node.LastCheckedAt), nullableTime(node.LastAssignedAt),
		nullableTime(node.LastHeartbeatAt), formatTime(node.CreatedAt), formatTime(node.UpdatedAt))
	return err
}

// UpdateNode is retained for internal recovery paths and tests; the HTTP API no
// longer accepts manually registered nodes.
func (s *Store) UpdateNode(ctx context.Context, node model.Node) error {
	manual, err := encodePipelines(manualPipelines(node))
	if err != nil {
		return err
	}
	discovered, err := encodePipelines(node.DiscoveredPipelines)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE nodes SET name = ?, provider = ?, base_url = ?, binding = ?,
host_id = ?, client_id = ?, resource_id = ?, worker_url = ?, pipelines_json = ?, discovered_pipelines_json = ?,
auto_pipelines = ?, last_discovery_attempt_at = ?, last_discovered_at = ?, discovery_error = ?, enabled = ?, health = ?,
status_message = ?, last_checked_at = ?, last_heartbeat_at = ?, updated_at = ?
WHERE id = ? AND NOT EXISTS (SELECT 1 FROM host_blocks WHERE host_blocks.host_id = nodes.host_id) AND NOT EXISTS
(SELECT 1 FROM jobs WHERE jobs.node_id = nodes.id AND jobs.status = 'running')`, node.Name, node.Provider,
		node.BaseURL, node.Binding, node.HostID, node.ClientID, node.ResourceID, node.WorkerURL, manual, discovered,
		node.AutoPipelines, nullableTime(node.LastDiscoveryAttemptAt), nullableTime(node.LastDiscoveredAt),
		node.DiscoveryError, node.Enabled, node.Health, node.StatusMessage, nullableTime(node.LastCheckedAt),
		nullableTime(node.LastHeartbeatAt), formatTime(node.UpdatedAt), node.ID)
	if err != nil {
		return err
	}
	if count, countErr := result.RowsAffected(); countErr != nil {
		return countErr
	} else if count > 0 {
		return nil
	}
	return s.nodeMutationError(ctx, node.ID)
}

func (s *Store) nodeMutationError(ctx context.Context, id string) error {
	var blocked bool
	var running bool
	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM host_blocks WHERE host_id = (SELECT host_id FROM nodes WHERE id = ?)),
EXISTS(SELECT 1 FROM jobs WHERE node_id = ? AND status = 'running'),
EXISTS(SELECT 1 FROM nodes WHERE id = ?)`, id, id, id).Scan(&blocked, &running, &exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	if blocked {
		return ErrHostBlocked
	}
	if running {
		return ErrNodeBusy
	}
	return ErrNotFound
}

// ApplyHeartbeat stores the catalog and the effective resource allowlists
// atomically. The monitor receives the same filtered names as the scheduler.
func (s *Store) ApplyHeartbeat(ctx context.Context, heartbeat *model.ClientHeartbeat, now time.Time) ([]model.Node, []string, error) {
	warnings := []string{}
	nodes, err := s.syncClientResources(ctx, heartbeat, heartbeat.WorkerURL, now, &warnings)
	return nodes, warnings, err
}

func (s *Store) syncClientResources(ctx context.Context, heartbeat *model.ClientHeartbeat, workerURL string, now time.Time, warnings *[]string) ([]model.Node, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if err := syncPublications(ctx, tx, heartbeat, now, warnings); err != nil {
		return nil, err
	}
	nodeIDs := make([]string, 0, len(heartbeat.Resources))
	seen := make(map[string]bool, len(heartbeat.Resources))
	for _, resource := range heartbeat.Resources {
		nodeID := NodeID(heartbeat.ClientID, resource.ID)
		if seen[nodeID] {
			continue
		}
		seen[nodeID] = true
		host, capacity := heartbeat.HostID, resource.Capacity
		if capacity == 0 {
			capacity = 1
		}
		if resource.Capability.Target == provider.Slots {
			host = ""
		}
		// Keep the old route for cancellation/recovery. Do not admit new work
		// on a replacement until the running or uncertain job has been resolved.
		var pinned bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM nodes WHERE id=? AND
 (binding<>? OR base_url<>? OR provider<>? OR host_id<>?) AND EXISTS
 (SELECT 1 FROM jobs WHERE node_id=nodes.id AND (status='running' OR slot_held=1)))`,
			nodeID, resource.Binding, ResourceURL(workerURL, resource.ID), resource.Provider, host).Scan(&pinned)
		if err != nil {
			return nil, err
		}
		if pinned {
			continue
		}
		nodeIDs = append(nodeIDs, nodeID)
		manual, err := encodePipelines(resource.Pipelines)
		if err != nil {
			return nil, err
		}
		// Toggling auto discovery or changing the endpoint invalidates the
		// previous discovered set because the workflows may differ. Keeping it
		// in manual mode lets the console show the last manual discovery.
		resetDiscovery := `nodes.binding <> excluded.binding OR nodes.capability_json <> excluded.capability_json OR nodes.auto_pipelines <> excluded.auto_pipelines OR nodes.base_url <> excluded.base_url
    OR nodes.provider <> excluded.provider OR nodes.host_id <> excluded.host_id`
		_, err = tx.ExecContext(ctx, `INSERT INTO nodes
(capacity,capability_json,id, name, provider, base_url, binding, host_id, client_id, resource_id, worker_url,
pipelines_json, discovered_pipelines_json, auto_pipelines, last_discovery_attempt_at, last_discovered_at,
discovery_error, enabled, blocked, health, status_message, last_checked_at, last_assigned_at,
last_heartbeat_at, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '[]', ?, NULL, NULL, '', ?, 0, 'unknown', '', NULL, NULL, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
capacity=excluded.capacity,capability_json=excluded.capability_json,
name = excluded.name,
provider = excluded.provider,
base_url = excluded.base_url,
binding = excluded.binding,
host_id = excluded.host_id,
pipelines_json = excluded.pipelines_json,
auto_pipelines = excluded.auto_pipelines,
discovered_pipelines_json = CASE WHEN `+resetDiscovery+` THEN '[]' ELSE nodes.discovered_pipelines_json END,
last_discovery_attempt_at = CASE WHEN `+resetDiscovery+` THEN NULL ELSE nodes.last_discovery_attempt_at END,
last_discovered_at = CASE WHEN `+resetDiscovery+` THEN NULL ELSE nodes.last_discovered_at END,
discovery_error = CASE WHEN `+resetDiscovery+` THEN '' ELSE nodes.discovery_error END,
enabled = excluded.enabled,
health = CASE WHEN nodes.binding<>excluded.binding OR nodes.base_url <> excluded.base_url OR nodes.provider <> excluded.provider
    OR nodes.host_id <> excluded.host_id THEN 'unknown' ELSE nodes.health END,
status_message = CASE WHEN nodes.binding<>excluded.binding OR nodes.base_url <> excluded.base_url OR nodes.provider <> excluded.provider
    OR nodes.host_id <> excluded.host_id THEN '' ELSE nodes.status_message END,
last_checked_at = CASE WHEN nodes.binding<>excluded.binding OR nodes.base_url <> excluded.base_url OR nodes.provider <> excluded.provider
    OR nodes.host_id <> excluded.host_id THEN NULL ELSE nodes.last_checked_at END,
worker_url = excluded.worker_url,
last_heartbeat_at = excluded.last_heartbeat_at,
updated_at = excluded.updated_at`,
			capacity, encode(resource.Capability), nodeID, resource.Name, resource.Provider, ResourceURL(workerURL, resource.ID), resource.Binding,
			host, heartbeat.ClientID, resource.ID, workerURL, string(manual), resource.AutoPipelines,
			resource.Enabled, formatTime(now), formatTime(now), formatTime(now))
		if err != nil {
			return nil, err
		}
		if err := replaceConflicts(ctx, tx, nodeID, false, resource.Conflicts); err != nil {
			return nil, err
		}
		if !resource.AutoPipelines {
			if err := replaceConflicts(ctx, tx, nodeID, true, nil); err != nil {
				return nil, err
			}
		}
	}

	missing := `client_id = ?`
	missingArgs := []any{heartbeat.ClientID}
	if len(nodeIDs) > 0 {
		missing += ` AND id NOT IN (` + placeholders(len(nodeIDs)) + `)`
		for _, nodeID := range nodeIDs {
			missingArgs = append(missingArgs, nodeID)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM nodes WHERE `+missing+` AND NOT EXISTS
(SELECT 1 FROM jobs WHERE jobs.node_id = nodes.id AND (jobs.status = 'running' OR jobs.slot_held=1))`, missingArgs...); err != nil {
		return nil, err
	}
	busyArgs := append([]any{"client 已不再上报该资源；等待运行中的任务结束后移除", formatTime(now)}, missingArgs...)
	if _, err := tx.ExecContext(ctx, `UPDATE nodes SET enabled = 0, health = 'offline',
status_message = ?, updated_at = ? WHERE `+missing+` AND EXISTS
(SELECT 1 FROM jobs WHERE jobs.node_id = nodes.id AND (jobs.status = 'running' OR jobs.slot_held=1))`, busyArgs...); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	nodes := make([]model.Node, 0, len(nodeIDs))
	for _, nodeID := range nodeIDs {
		node, err := s.GetNode(ctx, nodeID)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, node)
	}
	return nodes, nil
}

// RemoveStaleClientNodes removes resources whose client stopped reporting. The
// cutoff is compared in SQLite so RFC 3339 fractional seconds order correctly.
func (s *Store) RemoveStaleClientNodes(ctx context.Context, cutoff time.Time) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	stale := `client_id <> '' AND (last_heartbeat_at IS NULL OR julianday(last_heartbeat_at) < julianday(?))
AND NOT EXISTS (SELECT 1 FROM jobs WHERE jobs.node_id = nodes.id AND (jobs.status = 'running' OR jobs.slot_held=1))`
	result, err := tx.ExecContext(ctx, `DELETE FROM nodes WHERE `+stale, formatTime(cutoff))
	if err != nil {
		return 0, err
	}
	removed, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE nodes SET enabled = 0, health = 'offline',
status_message = 'client 心跳已过期；等待运行中的任务结束后移除', updated_at = ?
WHERE client_id <> '' AND (last_heartbeat_at IS NULL OR julianday(last_heartbeat_at) < julianday(?))
AND EXISTS (SELECT 1 FROM jobs WHERE jobs.node_id = nodes.id AND (jobs.status = 'running' OR jobs.slot_held=1))`,
		formatTime(time.Now()), formatTime(cutoff)); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return int(removed), nil
}

func placeholders(count int) string {
	return strings.TrimSuffix(strings.Repeat("?,", count), ",")
}

func (s *Store) UpdateNodeHealth(ctx context.Context, id string, expectedProvider model.Provider, expectedBaseURL, binding string,
	health model.Health, message string, checkedAt time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE nodes SET health = ?,
status_message = CASE WHEN blocked = 1 THEN status_message ELSE ? END,
last_checked_at = ?, updated_at = ? WHERE id = ? AND provider = ? AND base_url = ? AND binding=?`,
		health, message, formatTime(checkedAt), formatTime(checkedAt), id, expectedProvider, expectedBaseURL, binding)
	// A configuration edit invalidates an in-flight probe; a zero-row update is
	// intentionally ignored because the probe belongs to the old endpoint.
	return err
}

// SetNodeDiscoveryFailure records the last failure without discarding the
// pipelines from the previous successful discovery.
func (s *Store) SetNodeDiscoveryFailure(ctx context.Context, node model.Node, message string, attemptedAt time.Time) error {
	message = strings.TrimSpace(message)
	if len([]rune(message)) > 1000 {
		message = string([]rune(message)[:1000])
	}
	timestamp := formatTime(attemptedAt)
	result, err := s.db.ExecContext(ctx, `UPDATE nodes SET last_discovery_attempt_at = ?, discovery_error = ?,
updated_at = ? WHERE id = ? AND provider = ? AND base_url = ? AND host_id = ? AND binding=?`,
		timestamp, message, timestamp, node.ID, node.Provider, node.BaseURL, node.HostID, node.Binding)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrNodeChanged
	}
	return nil
}

func (s *Store) HostBlocked(ctx context.Context, hostID string) (bool, error) {
	var blocked bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM host_blocks WHERE host_id = ?)`, hostID).Scan(&blocked)
	return blocked, err
}

func (s *Store) BlockHost(ctx context.Context, hostID, jobID, reason string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := formatTime(time.Now())
	if _, err := tx.ExecContext(ctx, `INSERT INTO host_blocks(host_id, job_id, reason, created_at) VALUES (?, ?, ?, ?)
ON CONFLICT(host_id) DO UPDATE SET job_id = excluded.job_id, reason = excluded.reason`, hostID, jobID, reason, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE nodes SET blocked = 1, status_message = ?, updated_at = ? WHERE host_id = ?`,
		reason, now, hostID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) UnblockHost(ctx context.Context, hostID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM host_blocks WHERE host_id = ?`, hostID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE nodes SET blocked = 0, health = 'unknown', status_message = '',
last_checked_at = NULL, updated_at = ? WHERE host_id = ?`, formatTime(time.Now()), hostID); err != nil {
		return err
	}
	return tx.Commit()
}

func requireAffected(result sql.Result) error {
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrNotFound
	}
	return nil
}

// A paused Client may still have pinned resources missing from the latest
// heartbeat. Include all its routes, pending slots and quarantined hosts.
func (s *Store) CanRestartClient(ctx context.Context, client string) (bool, error) {
	var ready bool
	err := s.db.QueryRowContext(ctx, `SELECT NOT EXISTS(
 SELECT 1 FROM nodes n WHERE n.client_id=? AND (
 n.enabled=1 OR EXISTS(SELECT 1 FROM jobs j WHERE j.node_id=n.id AND (j.status='running' OR j.slot_held=1))
 OR EXISTS(SELECT 1 FROM host_blocks h WHERE h.host_id=n.host_id)))`, client).Scan(&ready)
	return ready, err
}
