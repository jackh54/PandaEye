package store

import (
	"context"
	"time"
)

// ReviewSkip hides a player from the staff review queue until Until.
type ReviewSkip struct {
	TenantID   string
	PlayerUUID string
	SkippedBy  string
	Note       string
	Until      time.Time
	CreatedAt  time.Time
}

// ReviewStore backs the staff review queue (ARCHITECTURE 5.8).
type ReviewStore interface {
	// UpsertReviewSkip inserts k, or replaces the player's existing skip.
	UpsertReviewSkip(ctx context.Context, k ReviewSkip) error
	// ReviewCandidates returns, newest first and capped, the tenant's open non-corrective verdicts
	// created in the 7 days before now, of players who have no verdict decided by staff in the last
	// 30 days (by the verdict's creation time) and no review skip still in force at now.
	ReviewCandidates(ctx context.Context, tenantID string, now time.Time) ([]Verdict, error)
	// CountPlayerVerdicts counts the verdicts created in the 7 days before now for each of players;
	// players without any are absent from the map.
	CountPlayerVerdicts(ctx context.Context, tenantID string, players []string, now time.Time) (map[string]int, error)
}
