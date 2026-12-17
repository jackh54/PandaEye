package api

import (
	"context"
	"testing"
	"time"

	"github.com/jackh54/PandaEye/cloud/internal/identity"
	"github.com/jackh54/PandaEye/cloud/internal/store"
	pb "github.com/jackh54/PandaEye/cloud/internal/wire/pandaeyev1"
)

// reviewVerdict stores an open ALERT of player with the given checks and score, created age ago.
func (e *env) reviewVerdict(player string, score float64, age time.Duration, checks ...string) *store.Verdict {
	e.t.Helper()
	id := identity.NewUUID().String()
	v := verdictFixture(tenantA, id, srv1, player, "Steve", pb.Action_ACTION_ALERT, fixedNow.Add(-age))
	v.Score, v.Checks = score, checks
	_, err := e.d.Store.UpsertVerdict(context.Background(), v)
	check(e.t, err)
	return v
}

// reviewKey authenticates by API key: it stays valid when the test moves the clock, unlike an assertion.
func (e *env) reviewKey(scopes ...string) reqOpt {
	_, tok := e.apiKey(tenantA, scopes...)
	return bearer(tok)
}

func (e *env) reviewQueue(query string) []map[string]any {
	e.t.Helper()
	var out []map[string]any
	for _, it := range e.must(200, "GET", "/api/v1/review/queue"+query, nil, e.reviewKey(store.ScopeRead)).json(e.t)["items"].([]any) {
		out = append(out, it.(map[string]any))
	}
	return out
}

func queuePlayers(items []map[string]any) []string {
	var out []string
	for _, it := range items {
		out = append(out, it["verdict"].(map[string]any)["player_uuid"].(string))
	}
	return out
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestReviewQueueSelection(t *testing.T) {
	e := newEnv(t)
	const (
		pDup    = "aaaaaaaa-1000-4000-8000-000000000001"
		pTie    = "aaaaaaaa-1000-4000-8000-000000000002"
		pMove   = "aaaaaaaa-1000-4000-8000-000000000003"
		pNon    = "aaaaaaaa-1000-4000-8000-000000000004"
		pCorr   = "aaaaaaaa-1000-4000-8000-000000000005"
		pOld    = "aaaaaaaa-1000-4000-8000-000000000006"
		pStaff  = "aaaaaaaa-1000-4000-8000-000000000007"
		pSkip   = "aaaaaaaa-1000-4000-8000-000000000008"
		pLow    = "aaaaaaaa-1000-4000-8000-000000000009"
		pOtherT = "aaaaaaaa-1000-4000-8000-00000000000a"
		pVel    = "aaaaaaaa-1000-4000-8000-00000000000b"
	)
	e.reviewVerdict(pDup, 50, 3*time.Hour, "killaura.hitbox")
	high := e.reviewVerdict(pDup, 90, 2*time.Hour, "reach.distance", "movement.speed")
	e.reviewVerdict(pDup, 60, time.Hour, "aim.snap")
	e.reviewVerdict(pTie, 70, 5*time.Hour, "aim.gcd")
	newest := e.reviewVerdict(pTie, 70, 4*time.Hour, "autoclicker.cps")
	moveV := e.reviewVerdict(pMove, 80, time.Hour, "movement.fly", "aim.snap")
	moveV.Category = pb.Category_CATEGORY_MOVEMENT
	e.reviewVerdict(pNon, 200, time.Hour, "movement.fly", "scaffold.face")
	e.reviewVerdict(pVel, 200, time.Hour, "velocity.horizontal", "velocity.vertical")
	corr := verdictFixture(tenantA, identity.NewUUID().String(), srv1, pCorr, "Steve", pb.Action_ACTION_UNBAN, fixedNow.Add(-time.Hour))
	corr.Score = 200
	_, err := e.d.Store.UpsertVerdict(context.Background(), corr)
	check(t, err)
	e.reviewVerdict(pOld, 200, 7*24*time.Hour+time.Minute, "killaura.hitbox")
	e.reviewVerdict(pLow, 10, time.Hour, "aim.snap")
	// pStaff has an open verdict and another one staff already decided.
	decided := e.reviewVerdict(pStaff, 99, 2*time.Hour, "killaura.hitbox")
	e.reviewVerdict(pStaff, 99, time.Hour, "killaura.hitbox")
	e.must(200, "POST", "/api/v1/verdicts/"+decided.ID+"/confirm", map[string]string{}, as(tenantA, "staff"))
	e.reviewVerdict(pSkip, 99, time.Hour, "killaura.hitbox")
	e.must(204, "POST", "/api/v1/review/skip", map[string]any{"player": pSkip, "days": 1}, as(tenantA, "staff"))
	other := verdictFixture(tenantB, identity.NewUUID().String(), srvB, pOtherT, "Alex", pb.Action_ACTION_ALERT, fixedNow.Add(-time.Hour))
	_, err = e.d.Store.UpsertVerdict(context.Background(), other)
	check(t, err)

	items := e.reviewQueue("")
	if got, want := queuePlayers(items), []string{pDup, pMove, pTie, pLow}; !sameStrings(got, want) {
		t.Fatalf("queue players %v, want %v", got, want)
	}
	first := items[0]
	if id := first["verdict"].(map[string]any)["id"]; id != high.ID {
		t.Errorf("player with several verdicts: got verdict %v, want the highest score %s", id, high.ID)
	}
	if got := first["combat_checks"].([]any); len(got) != 1 || got[0] != "reach.distance" {
		t.Errorf("combat_checks %v", got)
	}
	if first["player_verdicts_7d"] != float64(3) {
		t.Errorf("player_verdicts_7d %v, want 3", first["player_verdicts_7d"])
	}
	if got := items[1]["combat_checks"].([]any); len(got) != 1 || got[0] != "aim.snap" {
		t.Errorf("combat check inside a movement verdict: %v", got)
	}
	if id := items[2]["verdict"].(map[string]any)["id"]; id != newest.ID {
		t.Errorf("tied scores: got verdict %v, want the newest %s", id, newest.ID)
	}
	if got := queuePlayers(e.reviewQueue("?limit=2")); !sameStrings(got, []string{pDup, pMove}) {
		t.Errorf("limit=2: %v", got)
	}

	// A skip ends after its days; the player returns while the verdict is still inside the window.
	e.setNow(fixedNow.Add(36 * time.Hour))
	if got := queuePlayers(e.reviewQueue("?limit=50")); len(got) != 5 || !contains(got, pSkip) {
		t.Errorf("after the skip expired: %v", got)
	}
}

func TestReviewQueueLimit(t *testing.T) {
	e := newEnv(t)
	for _, q := range []string{"?limit=0", "?limit=51", "?limit=-1", "?limit=abc", "?limit="} {
		want := 400
		if q == "?limit=" {
			want = 200 // an empty value is the default
		}
		e.must(want, "GET", "/api/v1/review/queue"+q, nil, as(tenantA, "viewer"))
	}
	e.must(200, "GET", "/api/v1/review/queue?limit=50", nil, as(tenantA, "viewer"))
	if items := e.reviewQueue(""); len(items) != 0 {
		t.Fatalf("empty tenant: %v", items)
	}
}

func TestReviewSkip(t *testing.T) {
	e := newEnv(t)
	const p = "aaaaaaaa-2000-4000-8000-000000000001"
	staff := e.reviewKey(store.ScopeVerdictsWrite)
	for name, body := range map[string]any{
		"bad uuid":      map[string]any{"player": "nope"},
		"missing":       map[string]any{},
		"days zero":     map[string]any{"player": p, "days": 0},
		"days too many": map[string]any{"player": p, "days": 31},
		"note too long": map[string]any{"player": p, "note": string(make([]byte, 1001))},
	} {
		if r := e.do("POST", "/api/v1/review/skip", body, staff); r.status != 400 {
			t.Errorf("%s: status %d, want 400: %s", name, r.status, r.body)
		}
	}
	e.must(403, "POST", "/api/v1/review/skip", map[string]any{"player": p}, as(tenantA, "viewer"))

	e.reviewVerdict(p, 90, time.Hour, "killaura.hitbox")
	e.must(204, "POST", "/api/v1/review/skip", map[string]any{"player": p, "note": "watching"}, staff)
	if got := e.reviewQueue(""); len(got) != 0 {
		t.Fatalf("skipped player in queue: %v", got)
	}
	e.setNow(fixedNow.Add(7*24*time.Hour - time.Hour))
	e.reviewVerdict(p, 90, time.Minute, "killaura.hitbox")
	if got := e.reviewQueue(""); len(got) != 0 {
		t.Fatalf("default skip ended early: %v", got)
	}
	e.setNow(fixedNow.Add(7*24*time.Hour + time.Hour))
	e.reviewVerdict(p, 90, -7*24*time.Hour, "killaura.hitbox")
	if got := e.reviewQueue(""); len(got) != 1 {
		t.Fatalf("default skip (7 days) did not end: %v", got)
	}
	// Skipping again replaces the earlier skip.
	e.must(204, "POST", "/api/v1/review/skip", map[string]any{"player": p, "days": 30}, e.reviewKey(store.ScopeVerdictsWrite))
	if got := e.reviewQueue(""); len(got) != 0 {
		t.Fatalf("re-skip: %v", got)
	}
}

func TestReviewErasureRemovesSkip(t *testing.T) {
	e := newEnv(t)
	const p = "aaaaaaaa-3000-4000-8000-000000000001"
	e.reviewVerdict(p, 90, time.Hour, "killaura.hitbox")
	e.must(204, "POST", "/api/v1/review/skip", map[string]any{"player": p, "days": 30}, as(tenantA, "staff"))
	r := e.must(200, "DELETE", "/api/v1/players/"+p, nil, as(tenantA, "owner"))
	if n := r.json(t)["counts"].(map[string]any)["review_skips"]; n != float64(1) {
		t.Fatalf("review_skips erased: %v", n)
	}
	e.reviewVerdict(p, 90, time.Minute, "killaura.hitbox")
	if got := e.reviewQueue(""); len(got) != 1 {
		t.Fatalf("skip survived the erasure: %v", got)
	}
}
