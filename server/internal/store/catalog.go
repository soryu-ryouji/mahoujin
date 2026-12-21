package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"mahoujin/server/internal/model"
)

// Read metadata and publisher availability in a single snapshot. Joining from
// persistent publications keeps disconnected Clients visible after node expiry.
// Neither the workflow graph nor job payloads are needed to list the catalog.
func (s *Store) ListPipelines(ctx context.Context, staleBefore time.Time) ([]model.CatalogEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT p.name,p.provider,p.kind,p.description,p.input_schema,p.outputs_json,p.updated_at,
       pp.revision,pp.client_id,COALESCE(n.name,pp.resource_id),n.last_heartbeat_at,
       COALESCE(n.enabled,0),COALESCE(n.health,'offline'),
       COALESCE(json_extract(n.capability_json,'$.fileUpload'),0),
       EXISTS(SELECT 1 FROM host_blocks WHERE host_id=n.host_id),
       EXISTS(SELECT 1 FROM json_each(CASE WHEN pp.discovered=1 THEN n.discovered_pipelines_json
                                         ELSE n.pipelines_json END) WHERE value=p.name),
       CASE WHEN n.host_id<>'' THEN
           EXISTS(SELECT 1 FROM jobs WHERE host_id=n.host_id AND status='running')
       ELSE (SELECT count(*) FROM jobs WHERE node_id=n.id AND (status='running' OR slot_held=1)) >= COALESCE(n.capacity,1)
       END
FROM pipeline_publishers pp JOIN pipelines p ON p.name=pp.name
LEFT JOIN nodes n ON n.client_id=pp.client_id AND n.resource_id=pp.resource_id
ORDER BY p.name,pp.client_id,pp.resource_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []model.CatalogEntry{}
	for rows.Next() {
		var p model.CatalogEntry
		var r model.CatalogResource
		var schema, outputs, updated, health string
		var heartbeat sql.NullString
		var enabled, upload, blocked, active, busy bool
		if err := rows.Scan(&p.Name, &p.Provider, &p.Kind, &p.Description, &schema, &outputs, &updated,
			&p.Revision, &r.ClientID, &r.Name, &heartbeat, &enabled, &health, &upload, &blocked, &active, &busy); err != nil {
			return nil, err
		}
		if len(items) == 0 || items[len(items)-1].Name != p.Name {
			if err := json.Unmarshal([]byte(schema), &p.InputSchema); err != nil {
				return nil, err
			}
			if err := json.Unmarshal([]byte(outputs), &p.Outputs); err != nil {
				return nil, err
			}
			p.UpdatedAt = parseTime(updated)
			items = append(items, p)
		}
		entry := &items[len(items)-1]
		switch {
		case !heartbeat.Valid || parseTime(heartbeat.String).Before(staleBefore):
			r.Status = "client_offline"
		case !enabled:
			r.Status = "disabled"
		case blocked:
			r.Status = "blocked"
		case health != string(model.HealthOnline):
			r.Status = health
		case !active: // Waiting for Client confirmation after a partial scan.
			r.Status = "unknown"
		default:
			r.Status = "online"
			if busy {
				r.Status = "busy"
			}
			entry.OnlineResources++
			if upload {
				entry.UploadResources++
			}
		}
		entry.Resources = append(entry.Resources, r)
	}
	return items, rows.Err()
}
