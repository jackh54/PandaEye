package api

import (
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/jackh54/PandaEye/cloud/internal/checks"
	"github.com/jackh54/PandaEye/cloud/internal/store"
	pb "github.com/jackh54/PandaEye/cloud/internal/wire/pandaeyev1"
)

const (
	defaultReviewLimit = 10
	maxReviewLimit     = 50
	defaultSkipDays    = 7
	maxSkipDays        = 30
)

type reviewItemJSON struct {
	Verdict          verdictJSON `json:"verdict"`
	CombatChecks     []string    `json:"combat_checks"`
	PlayerVerdicts7d int         `json:"player_verdicts_7d"`
}

// combatChecks returns the checks of a verdict that belong to a combat category. Record-only checks
// (velocity.*) share the combat category but are not what staff review here.
func combatChecks(ids []string) []string {
	out := []string{}
	for _, id := range ids {
		sp, ok := checks.Lookup(id)
		if ok && !sp.RecordOnly && (sp.Category == pb.Category_CATEGORY_HEURISTICS || sp.Category == pb.Category_CATEGORY_AUTO_CLICKER) {
			out = append(out, id)
		}
	}
	return out
}

func (s *Service) handleReviewQueue(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	limit := defaultReviewLimit
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxReviewLimit {
			return badRequest("limit must be between 1 and %d", maxReviewLimit)
		}
		limit = n
	}
	ctx := r.Context()
	candidates, err := s.d.Store.ReviewCandidates(ctx, rc.tenant(), rc.now)
	if err != nil {
		return err
	}
	// One verdict per player: the highest score, the newest on a tie.
	type pick struct {
		v      *store.Verdict
		combat []string
	}
	best := map[string]pick{}
	for i := range candidates {
		v := &candidates[i]
		combat := combatChecks(v.Checks)
		if len(combat) == 0 {
			continue
		}
		if cur, ok := best[v.PlayerUUID]; ok && (cur.v.Score > v.Score || cur.v.Score == v.Score && cur.v.CreatedAt.After(v.CreatedAt)) {
			continue
		}
		best[v.PlayerUUID] = pick{v, combat}
	}
	picks := make([]pick, 0, len(best))
	for _, p := range best {
		picks = append(picks, p)
	}
	sort.Slice(picks, func(i, j int) bool {
		a, b := picks[i].v, picks[j].v
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.After(b.CreatedAt)
		}
		return a.ID < b.ID
	})
	if len(picks) > limit {
		picks = picks[:limit]
	}
	players := make([]string, len(picks))
	for i, p := range picks {
		players[i] = p.v.PlayerUUID
	}
	counts, err := s.d.Store.CountPlayerVerdicts(ctx, rc.tenant(), players, rc.now)
	if err != nil {
		return err
	}
	l := s.lookups(ctx, rc.tenant())
	items := make([]reviewItemJSON, 0, len(picks))
	for _, p := range picks {
		items = append(items, reviewItemJSON{Verdict: l.verdict(p.v), CombatChecks: p.combat, PlayerVerdicts7d: counts[p.v.PlayerUUID]})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
	return nil
}

type reviewSkipReq struct {
	Player string `json:"player"`
	Days   *int   `json:"days"`
	Note   string `json:"note"`
}

func (s *Service) handleReviewSkip(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var req reviewSkipReq
	if err := decodeBody(r, &req); err != nil {
		return err
	}
	player, err := parsePlayer(req.Player)
	if err != nil {
		return err
	}
	days := defaultSkipDays
	if req.Days != nil {
		days = *req.Days
	}
	if days < 1 || days > maxSkipDays {
		return badRequest("days must be between 1 and %d", maxSkipDays)
	}
	note, err := noteReq{Note: req.Note}.clean()
	if err != nil {
		return err
	}
	err = s.d.Store.UpsertReviewSkip(r.Context(), store.ReviewSkip{TenantID: rc.tenant(), PlayerUUID: player, SkippedBy: rc.p.name,
		Note: note, Until: rc.now.Add(time.Duration(days) * 24 * time.Hour), CreatedAt: rc.now})
	if err != nil {
		return err
	}
	s.auditRC(r, rc, "review.skip", player, map[string]any{"days": days, "note": note})
	w.WriteHeader(http.StatusNoContent)
	return nil
}
