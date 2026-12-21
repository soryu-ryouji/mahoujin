package store

import (
	"context"
	"time"

	"mahoujin/server/internal/model"
)

// An uncertain submission consumes one slot, not the entire pool.
func (s *Store) HoldSlot(ctx context.Context, id string, status model.JobStatus, message string) error {
	now := formatTime(time.Now())
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET slot_held=1,status=?,error=?,updated_at=?,finished_at=?
 WHERE id=? AND status='running' AND host_id='' AND node_id<>''`, status, message, now, now, id)
	if err != nil {
		return err
	}
	return requireAffected(result)
}

func (s *Store) ReleaseSlot(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET slot_held=0,updated_at=?
 WHERE id=? AND slot_held=1 AND host_id='' AND status IN ('failed','cancelled')`, formatTime(time.Now()), id)
	if err != nil {
		return err
	}
	return requireAffected(result)
}
