package desktop

import (
	"context"
	"database/sql"
	"time"
)

// Private metadata only. Web times are offsets from Send; a manual run can
// happen days later, so its time is the duration of that run instead.
type toolEvent struct {
	Kind  string
	MS    int64
	Block int
}

// A busy history must not stall the CLI pipe or discard a valid reply.
// Keep the latest 32 events even when a user repeatedly runs the same block.
func recordActivity(db *sql.DB, id int64, e toolEvent) {
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	_, _ = db.ExecContext(ctx, `INSERT INTO chat_activity(turn_id,kind,ms,block) VALUES(?,?,?,?)`, id, e.Kind, e.MS, e.Block)
	_, _ = db.ExecContext(ctx, `DELETE FROM chat_activity WHERE turn_id=? AND id <= (SELECT id FROM chat_activity WHERE turn_id=? ORDER BY id DESC LIMIT 1 OFFSET 32)`, id, id)
}

func loadActivity(ctx context.Context, db *sql.DB, thread string, turns []turn, byID map[int64]*turn) error {
	var exists bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='chat_activity')`).Scan(&exists); err != nil || !exists {
		return err
	}
	rows, err := db.QueryContext(ctx, `SELECT a.turn_id,a.kind,a.ms,a.block FROM turns t JOIN chat_activity a ON t.id=a.turn_id WHERE t.thread=? AND t.id BETWEEN ? AND ? ORDER BY a.id`, thread, turns[len(turns)-1].ID, turns[0].ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var e toolEvent
		if err := rows.Scan(&id, &e.Kind, &e.MS, &e.Block); err != nil {
			return err
		}
		if t := byID[id]; t != nil {
			t.Activity = append(t.Activity, e)
		}
	}
	return rows.Err()
}
