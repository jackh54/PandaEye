package sqlstore

import (
	"context"
	"strings"
	"time"

	"github.com/jackh54/PandaEye/cloud/internal/store"
	pb "github.com/jackh54/PandaEye/cloud/internal/wire/pandaeyev1"
)

const (
	reviewWindow = 7 * 24 * time.Hour
	// reviewDecidedWindow is how long a staff decision keeps a player out of the queue.
	reviewDecidedWindow = 30 * 24 * time.Hour
	// reviewScanLimit bounds the rows one queue query reads.
	reviewScanLimit = 5000
)

func (s *Store) UpsertReviewSkip(ctx context.Context, k store.ReviewSkip) error {
	_, err := s.exec(ctx, s.w, `INSERT INTO review_skips (tenant_id, player_uuid, skipped_by, note, until, created_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (tenant_id, player_uuid) DO UPDATE SET skipped_by = excluded.skipped_by, note = excluded.note,
		until = excluded.until, created_at = excluded.created_at`,
		k.TenantID, k.PlayerUUID, k.SkippedBy, k.Note, k.Until.UnixMicro(), orNow(k.CreatedAt).UnixMicro())
	return err
}

func (s *Store) ReviewCandidates(ctx context.Context, tenantID string, now time.Time) ([]store.Verdict, error) {
	rows, err := s.query(ctx, s.r, `SELECT `+verdictCols+` FROM verdicts v WHERE tenant_id = ? AND created_at >= ? AND status = ?
		AND action NOT IN (?, ?)
		AND NOT EXISTS (SELECT 1 FROM verdicts d WHERE d.tenant_id = v.tenant_id AND d.player_uuid = v.player_uuid
			AND d.created_at >= ? AND d.decided_by = ?)
		AND NOT EXISTS (SELECT 1 FROM review_skips k WHERE k.tenant_id = v.tenant_id AND k.player_uuid = v.player_uuid AND k.until > ?)
		ORDER BY created_at DESC, id DESC LIMIT ?`,
		tenantID, now.Add(-reviewWindow).UnixMicro(), store.StatusOpen, int64(pb.Action_ACTION_UNBAN), int64(pb.Action_ACTION_UNMITIGATE),
		now.Add(-reviewDecidedWindow).UnixMicro(), store.DecidedByStaff, now.UnixMicro(), reviewScanLimit)
	if err != nil {
		return nil, err
	}
	return s.scanVerdicts(rows)
}

func (s *Store) CountPlayerVerdicts(ctx context.Context, tenantID string, players []string, now time.Time) (map[string]int, error) {
	out := map[string]int{}
	if len(players) == 0 {
		return out, nil
	}
	args := []any{tenantID, now.Add(-reviewWindow).UnixMicro()}
	for _, p := range players {
		args = append(args, p)
	}
	rows, err := s.query(ctx, s.r, `SELECT player_uuid, COUNT(*) FROM verdicts WHERE tenant_id = ? AND created_at >= ?
		AND player_uuid IN (?`+strings.Repeat(", ?", len(players)-1)+`) GROUP BY player_uuid`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var player string
		var n int
		if err := rows.Scan(&player, &n); err != nil {
			return nil, mapErr(err)
		}
		out[player] = n
	}
	return out, rows.Err()
}
