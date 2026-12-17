// Package storetest is the conformance suite every store.Store implementation must pass. sqlstore runs
// it against sqlite always and against postgres when PE_TEST_POSTGRES_DSN is set.
package storetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackh54/PandaEye/cloud/internal/identity"
	"github.com/jackh54/PandaEye/cloud/internal/store"
	pb "github.com/jackh54/PandaEye/cloud/internal/wire/pandaeyev1"
)

// Opener returns a fresh, migrated, empty store for one subtest (closed by the opener's cleanup).
type Opener func(t *testing.T) store.Store

// Run runs the whole suite; every subtest gets its own store.
func Run(t *testing.T, open Opener) {
	tests := []struct {
		name string
		fn   func(t *testing.T, s store.Store)
	}{
		{"Tenants", testTenants},
		{"Licenses", testLicenses},
		{"Servers", testServers},
		{"Players", testPlayers},
		{"Verdicts", testVerdicts},
		{"PendingVerdicts", testPendingVerdicts},
		{"AcksAndBans", testAcksAndBans},
		{"Appeals", testAppeals},
		{"Labels", testLabels},
		{"VerdictDecisions", testVerdictDecisions},
		{"ModerationLabels", testModerationLabels},
		{"ModerationAgreement", testModerationAgreement},
		{"Clips", testClips},
		{"APIKeys", testAPIKeys},
		{"Reputation", testReputation},
		{"Usage", testUsage},
		{"ProbeStats", testProbeStats},
		{"Audit", testAudit},
		{"Erasure", testErasure},
		{"Review", testReview},
		{"Meta", testMeta},
		{"Retention", testRetention},
		{"ConcurrentWrites", testConcurrentWrites},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) { tc.fn(t, open(t)) })
	}
}

var (
	ctx = context.Background()
	t0  = time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got error %v, want %v", err, want)
	}
}

func newTenant(t *testing.T, s store.Store, name string) string {
	t.Helper()
	id := identity.NewTenantID()
	check(t, s.CreateTenant(ctx, store.NewTenant(id, name, identity.Slug(name)+"-"+id[2:8], t0)))
	return id
}

func uuid() string { return identity.NewUUID().String() }

func verdict(tenant, server, player string, action pb.Action, created time.Time) *store.Verdict {
	return &store.Verdict{
		ID: uuid(), TenantID: tenant, ServerID: server, PlayerUUID: player, PlayerName: "Steve", SessionID: "s1",
		Action: action, Category: pb.Category_CATEGORY_HEURISTICS, Score: 130, Confidence: 0.93, Reason: "Combat heuristics",
		Checks: []string{"killaura.hitbox", "aim.snap"}, Evidence: json.RawMessage(`{"score":130}`),
		Mitigations: []pb.Mitigation{pb.Mitigation_MITIGATION_HIT_CANCEL}, Strength: 0.5, Payload: []byte{1, 2, 3},
		AppealCode: "ABCDEFGHJK", CreatedAt: created,
	}
}

func testTenants(t *testing.T, s store.Store) {
	a := newTenant(t, s, "Network A")
	got, err := s.GetTenant(ctx, a)
	check(t, err)
	if got.Leniency != 4 || !got.Mitigations || got.Autoban || got.Plan != store.PlanFree || got.DiscordMinAction != pb.Action_ACTION_MITIGATE || !got.CreatedAt.Equal(t0) {
		t.Fatalf("defaults: %+v", got)
	}
	dup := store.NewTenant(identity.NewTenantID(), "Other", got.Slug, t0)
	wantErr(t, s.CreateTenant(ctx, dup), store.ErrConflict)
	_, err = s.GetTenant(ctx, identity.NewTenantID())
	wantErr(t, err, store.ErrNotFound)

	lvl, yes, hook, plan := 2, true, []byte{9, 9}, "pro"
	up, err := s.UpdateTenant(ctx, a, store.TenantPatch{Leniency: &lvl, Enforcement: &yes, DiscordWebhookEnc: &hook, Plan: &plan}, t0.Add(time.Hour))
	check(t, err)
	if up.Leniency != 2 || !up.Enforcement || string(up.DiscordWebhookEnc) != string(hook) || up.Plan != "pro" || !up.UpdatedAt.Equal(t0.Add(time.Hour)) || up.Autoban {
		t.Fatalf("patch: %+v", up)
	}
	var none []byte
	up, err = s.UpdateTenant(ctx, a, store.TenantPatch{DiscordWebhookEnc: &none}, t0)
	check(t, err)
	if up.DiscordWebhookEnc != nil {
		t.Fatal("webhook not cleared")
	}
	_, err = s.UpdateTenant(ctx, identity.NewTenantID(), store.TenantPatch{Leniency: &lvl}, t0)
	wantErr(t, err, store.ErrNotFound)

	check(t, s.RecordLicenseCheck(ctx, a, 5, t0, t0.Add(24*time.Hour)))
	check(t, s.SetOverLimitSince(ctx, a, t0))
	got, _ = s.GetTenant(ctx, a)
	if got.MaxServers != 5 || !got.LicenseVerifiedAt.Equal(t0) || !got.LicenseValidUntil.Equal(t0.Add(24*time.Hour)) || !got.OverLimitSince.Equal(t0) {
		t.Fatalf("licence check: %+v", got)
	}
	check(t, s.SetOverLimitSince(ctx, a, time.Time{}))
	got, _ = s.GetTenant(ctx, a)
	if !got.OverLimitSince.IsZero() {
		t.Fatal("over-limit not cleared")
	}
	wantErr(t, s.RecordLicenseCheck(ctx, identity.NewTenantID(), 1, t0, t0), store.ErrNotFound)

	b := newTenant(t, s, "Network B")
	ids, err := s.ListTenantIDs(ctx)
	check(t, err)
	if len(ids) != 2 {
		t.Fatalf("tenant ids %v", ids)
	}

	check(t, s.ReplaceTenantChecks(ctx, a, []store.TenantCheck{
		{CheckID: "reach.distance", Enabled: true, Overrides: map[string]float64{"limit": 3.1}},
		{CheckID: "autoclicker.cps", Enabled: true},
	}))
	check(t, s.ReplaceTenantChecks(ctx, b, []store.TenantCheck{{CheckID: "aim.gcd", Enabled: false}}))
	cs, err := s.ListTenantChecks(ctx, a)
	check(t, err)
	if len(cs) != 2 || cs[0].CheckID != "autoclicker.cps" || cs[1].Overrides["limit"] != 3.1 || !cs[1].Enabled {
		t.Fatalf("checks %+v", cs)
	}
	check(t, s.ReplaceTenantChecks(ctx, a, []store.TenantCheck{{CheckID: "aim.snap", Enabled: false}}))
	cs, _ = s.ListTenantChecks(ctx, a)
	if len(cs) != 1 || cs[0].CheckID != "aim.snap" || cs[0].Enabled {
		t.Fatalf("replace %+v", cs)
	}
	if cs, _ := s.ListTenantChecks(ctx, b); len(cs) != 1 || cs[0].CheckID != "aim.gcd" {
		t.Fatalf("other tenant touched: %+v", cs)
	}
}

func testLicenses(t *testing.T, s store.Store) {
	key := identity.LicenseKeyHMAC([]byte("pepper-pepper-pepper-pepper-pepp"), "KEY-1")
	nt := store.NewTenant(identity.NewTenantID(), "First", "first", t0)
	ten, lic, created, err := s.EnsureLicenseTenant(ctx, key, nt, t0)
	check(t, err)
	if !created || ten.ID != nt.ID || lic.TenantID != nt.ID {
		t.Fatalf("first use: %v %+v", created, ten)
	}
	ten2, _, created, err := s.EnsureLicenseTenant(ctx, key, store.NewTenant(identity.NewTenantID(), "Second", "second", t0), t0)
	check(t, err)
	if created || ten2.ID != nt.ID {
		t.Fatal("second use must map to the first tenant")
	}
	if ids, _ := s.ListTenantIDs(ctx); len(ids) != 1 {
		t.Fatalf("second tenant created: %v", ids)
	}
	_, _, _, err = s.EnsureLicenseTenant(ctx, identity.LicenseKeyHMAC([]byte("p"), "KEY-2"), store.NewTenant(identity.NewTenantID(), "Dup", "first", t0), t0)
	wantErr(t, err, store.ErrConflict)

	l, err := s.LookupLicense(ctx, key)
	check(t, err)
	if l.TenantID != nt.ID || !l.RevokedAt.IsZero() {
		t.Fatalf("lookup %+v", l)
	}
	key2 := identity.LicenseKeyHMAC([]byte("p"), "KEY-3")
	check(t, s.CreateLicense(ctx, nt.ID, key2, t0.Add(time.Minute)))
	wantErr(t, s.CreateLicense(ctx, nt.ID, key2, t0), store.ErrConflict)
	other := newTenant(t, s, "Other")
	wantErr(t, s.RevokeLicense(ctx, other, key, t0), store.ErrNotFound)
	check(t, s.RevokeLicense(ctx, nt.ID, key, t0.Add(time.Hour)))
	ls, err := s.ListLicenses(ctx, nt.ID)
	check(t, err)
	if len(ls) != 2 || string(ls[0].KeyHMAC) != string(key2) || ls[1].RevokedAt.IsZero() {
		t.Fatalf("licences %+v", ls)
	}
	_, l, created, err = s.EnsureLicenseTenant(ctx, key, store.NewTenant(identity.NewTenantID(), "X", "x", t0), t0)
	check(t, err)
	if created || l.RevokedAt.IsZero() {
		t.Fatal("revoked key must map to its tenant and report revocation")
	}
	_, err = s.LookupLicense(ctx, []byte("missing"))
	wantErr(t, err, store.ErrNotFound)
}

func testServers(t *testing.T, s store.Store) {
	a, b := newTenant(t, s, "A"), newTenant(t, s, "B")
	sid := uuid()
	srv := &store.Server{TenantID: a, ID: sid, Name: "SMP", Platform: pb.Platform_PLATFORM_PAPER, SecretHash: identity.HashSecret("s"), CreatedAt: t0}
	check(t, s.CreateServer(ctx, srv))
	wantErr(t, s.CreateServer(ctx, srv), store.ErrConflict)
	// The same server id in another tenant is a different server.
	check(t, s.CreateServer(ctx, &store.Server{TenantID: b, ID: sid, Name: "Other", SecretHash: identity.HashSecret("t"), CreatedAt: t0}))
	wantErr(t, s.CreateServer(ctx, &store.Server{TenantID: identity.NewTenantID(), ID: uuid(), SecretHash: []byte{1}}), store.ErrNotFound)

	got, err := s.GetServer(ctx, a, sid)
	check(t, err)
	if got.Name != "SMP" || got.Platform != pb.Platform_PLATFORM_PAPER || !identity.CheckSecret(got.SecretHash, "s") {
		t.Fatalf("server %+v", got)
	}
	if g, _ := s.GetServer(ctx, b, sid); g.Name != "Other" {
		t.Fatal("tenant isolation")
	}
	_, err = s.GetServer(ctx, a, uuid())
	wantErr(t, err, store.ErrNotFound)

	srv.Name, srv.PluginVersion, srv.InstanceID, srv.LastSeenAt = "SMP-2", "1.2.3", "inst", t0.Add(time.Minute)
	check(t, s.UpdateServerSeen(ctx, srv))
	check(t, s.AdvanceServerSeq(ctx, a, sid, 500, t0.Add(2*time.Minute)))
	check(t, s.AdvanceServerSeq(ctx, a, sid, 300, t0.Add(3*time.Minute)))
	got, _ = s.GetServer(ctx, a, sid)
	if got.Name != "SMP-2" || got.PluginVersion != "1.2.3" || got.InstanceID != "inst" || got.LastBatchSeq != 500 || !got.LastSeenAt.Equal(t0.Add(3*time.Minute)) {
		t.Fatalf("updated %+v", got)
	}
	if g, _ := s.GetServer(ctx, b, sid); g.LastBatchSeq != 0 {
		t.Fatal("seq leaked across tenants")
	}
	wantErr(t, s.AdvanceServerSeq(ctx, a, uuid(), 1, t0), store.ErrNotFound)

	for i := 0; i < 4; i++ {
		check(t, s.CreateServer(ctx, &store.Server{TenantID: a, ID: uuid(), SecretHash: []byte{1}, CreatedAt: t0.Add(time.Duration(i+1) * time.Second)}))
	}
	var seen []string
	page := store.Page{Limit: 2}
	for {
		list, next, err := s.ListServers(ctx, a, page)
		check(t, err)
		for _, v := range list {
			seen = append(seen, v.ID)
		}
		if next == "" {
			break
		}
		page.Cursor = next
	}
	if len(seen) != 5 || seen[4] != sid {
		t.Fatalf("pagination: %v", seen)
	}
	_, _, err = s.ListServers(ctx, a, store.Page{Cursor: "!!"})
	wantErr(t, err, store.ErrBadCursor)
}

func testPlayers(t *testing.T, s store.Store) {
	a, b := newTenant(t, s, "A"), newTenant(t, s, "B")
	p := uuid()
	check(t, s.UpsertPlayer(ctx, a, p, "Old_Name", "srv1", t0))
	check(t, s.UpsertPlayer(ctx, a, p, "New_Name", "srv2", t0.Add(time.Hour)))
	check(t, s.UpsertPlayer(ctx, a, p, "Old_Name", "srv3", t0.Add(30*time.Minute))) // late, older event
	got, err := s.GetPlayer(ctx, a, p)
	check(t, err)
	if got.LastName != "New_Name" || got.LastServerID != "srv2" || !got.FirstSeenAt.Equal(t0) || !got.LastSeenAt.Equal(t0.Add(time.Hour)) {
		t.Fatalf("player %+v", got)
	}
	if len(got.Names) != 2 || got.Names[0].Name != "New_Name" {
		t.Fatalf("names %+v", got.Names)
	}
	_, err = s.GetPlayer(ctx, b, p)
	wantErr(t, err, store.ErrNotFound)
	check(t, s.UpsertPlayer(ctx, a, uuid(), "OldXName", "srv1", t0))
	found, err := s.FindPlayersByName(ctx, a, "old_", 10)
	check(t, err)
	if len(found) != 1 || found[0].UUID != p {
		t.Fatalf("underscore must not be a wildcard: %+v", found)
	}
	found, _ = s.FindPlayersByName(ctx, a, "OLD", 10)
	if len(found) != 2 {
		t.Fatalf("case-insensitive prefix: %+v", found)
	}
	if found, _ := s.FindPlayersByName(ctx, b, "old", 10); len(found) != 0 {
		t.Fatal("tenant isolation")
	}
}

func testVerdicts(t *testing.T, s store.Store) {
	a, b := newTenant(t, s, "A"), newTenant(t, s, "B")
	srv, player := uuid(), uuid()
	v := verdict(a, srv, player, pb.Action_ACTION_BAN, t0)
	v.ClipIDs = []string{"c1"}
	v.BanDurationS = 3600
	created, err := s.UpsertVerdict(ctx, v)
	check(t, err)
	if !created {
		t.Fatal("not created")
	}
	again := *v
	again.Score = 1
	if created, err := s.UpsertVerdict(ctx, &again); err != nil || created {
		t.Fatalf("re-upsert must be a no-op: %v %v", created, err)
	}
	got, err := s.GetVerdict(ctx, a, v.ID)
	check(t, err)
	if got.Score != 130 || got.Status != store.StatusOpen || len(got.Checks) != 2 || got.ClipIDs[0] != "c1" || got.Mitigations[0] != pb.Mitigation_MITIGATION_HIT_CANCEL ||
		got.Strength != 0.5 || got.BanDurationS != 3600 || string(got.Payload) != "\x01\x02\x03" || got.AppealCode != "ABCDEFGHJK" || !got.CreatedAt.Equal(t0) {
		t.Fatalf("verdict %+v", got)
	}
	var ev map[string]any
	if err := json.Unmarshal(got.Evidence, &ev); err != nil || ev["score"] != 130.0 {
		t.Fatalf("evidence %s", got.Evidence)
	}
	_, err = s.GetVerdict(ctx, b, v.ID)
	wantErr(t, err, store.ErrNotFound)
	bad := verdict(a, srv, player, pb.Action_ACTION_ALERT, t0)
	bad.Evidence = json.RawMessage("{not json")
	_, err = s.UpsertVerdict(ctx, bad)
	wantErr(t, err, store.ErrInvalid)

	for i := 0; i < 5; i++ {
		x := verdict(a, srv, player, pb.Action_ACTION_ALERT, t0.Add(time.Duration(i+1)*time.Minute))
		x.SessionID = "s2"
		_, err := s.UpsertVerdict(ctx, x)
		check(t, err)
	}
	_, err = s.UpsertVerdict(ctx, verdict(b, srv, player, pb.Action_ACTION_ALERT, t0))
	check(t, err)
	all, next, err := s.ListVerdicts(ctx, a, store.VerdictFilter{Action: pb.Action_ACTION_ALERT}, store.Page{Limit: 3})
	check(t, err)
	if len(all) != 3 || next == "" || !all[0].CreatedAt.Equal(t0.Add(5*time.Minute)) {
		t.Fatalf("list page 1: %d %q", len(all), next)
	}
	rest, next, err := s.ListVerdicts(ctx, a, store.VerdictFilter{Action: pb.Action_ACTION_ALERT}, store.Page{Limit: 3, Cursor: next})
	check(t, err)
	if len(rest) != 2 || next != "" {
		t.Fatalf("list page 2: %d %q", len(rest), next)
	}
	win, _, _ := s.ListVerdicts(ctx, a, store.VerdictFilter{Since: t0.Add(2 * time.Minute), Until: t0.Add(4 * time.Minute), PlayerUUID: player, ServerID: srv}, store.Page{})
	if len(win) != 2 {
		t.Fatalf("time filter: %d", len(win))
	}
	sess, err := s.ListVerdictsBySession(ctx, a, "s2")
	check(t, err)
	if len(sess) != 5 || !sess[0].CreatedAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("by session %d", len(sess))
	}

	wantErr(t, s.SetVerdictStatus(ctx, a, v.ID, store.StatusConfirmed, store.StatusOverturned), store.ErrConflict)
	check(t, s.SetVerdictStatus(ctx, a, v.ID, store.StatusConfirmed, store.StatusOpen))
	wantErr(t, s.SetVerdictStatus(ctx, b, v.ID, store.StatusOverturned), store.ErrNotFound)
	if open, _, _ := s.ListVerdicts(ctx, a, store.VerdictFilter{Status: store.StatusConfirmed}, store.Page{}); len(open) != 1 {
		t.Fatal("status filter")
	}

	counts, err := s.VerdictCounts(ctx, a, t0)
	check(t, err)
	if len(counts) != 2 || counts[0].Action != pb.Action_ACTION_ALERT || counts[0].Count != 5 || counts[1].Count != 1 {
		t.Fatalf("counts %+v", counts)
	}
}

func testPendingVerdicts(t *testing.T, s store.Store) {
	a, b := newTenant(t, s, "A"), newTenant(t, s, "B")
	srv, other, player := uuid(), uuid(), uuid()
	now := t0.Add(48 * time.Hour)
	mk := func(action pb.Action, age time.Duration, mut func(v *store.Verdict)) string {
		v := verdict(a, srv, player, action, now.Add(-age))
		if mut != nil {
			mut(v)
		}
		_, err := s.UpsertVerdict(ctx, v)
		check(t, err)
		return v.ID
	}
	want := []string{
		mk(pb.Action_ACTION_UNBAN, 40*time.Hour, nil),      // never expires
		mk(pb.Action_ACTION_UNMITIGATE, 30*time.Hour, nil), // never expires
		mk(pb.Action_ACTION_BAN, 23*time.Hour, nil),
		mk(pb.Action_ACTION_MITIGATE, time.Hour, func(v *store.Verdict) { v.DeliveredAt = now.Add(-20 * time.Second) }),
		mk(pb.Action_ACTION_KICK, 4*time.Minute, nil),
	}
	mk(pb.Action_ACTION_BAN, 25*time.Hour, nil)                                                                   // too old
	mk(pb.Action_ACTION_KICK, 6*time.Minute, nil)                                                                 // kick too old
	mk(pb.Action_ACTION_ALERT, time.Minute, func(v *store.Verdict) { v.DeliveredAt = now.Add(-5 * time.Second) }) // delivered recently
	mk(pb.Action_ACTION_ALERT, time.Minute, func(v *store.Verdict) { v.Status = store.StatusExpired })
	mk(pb.Action_ACTION_ALERT, time.Minute, func(v *store.Verdict) { v.ServerID = other })
	acked := mk(pb.Action_ACTION_ALERT, time.Minute, nil)
	_, err := s.ApplyAck(ctx, store.Ack{TenantID: a, ServerID: srv, VerdictID: acked, At: now})
	check(t, err)
	_, err = s.UpsertVerdict(ctx, verdict(b, srv, player, pb.Action_ACTION_ALERT, now.Add(-time.Minute)))
	check(t, err)

	got, err := s.PendingVerdicts(ctx, a, store.PendingQuery{ServerID: srv, Now: now, DeliveredBefore: now.Add(-store.PendingResend)})
	check(t, err)
	if len(got) != len(want) {
		t.Fatalf("pending: got %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].ID != want[i] {
			t.Fatalf("pending[%d] = %s (%v), want %s (oldest first)", i, got[i].ID, got[i].Action, want[i])
		}
	}
	// A fresh connection gets recently delivered ones too.
	fresh, _ := s.PendingVerdicts(ctx, a, store.PendingQuery{ServerID: srv, Now: now, DeliveredBefore: now})
	if len(fresh) != len(want)+1 {
		t.Fatalf("fresh connection: %d", len(fresh))
	}
	if lim, _ := s.PendingVerdicts(ctx, a, store.PendingQuery{ServerID: srv, Now: now, DeliveredBefore: now, Limit: 2}); len(lim) != 2 {
		t.Fatal("limit")
	}
	check(t, s.MarkDelivered(ctx, a, []string{want[0], want[2]}, now))
	check(t, s.MarkDelivered(ctx, b, []string{want[1]}, now)) // other tenant: no effect
	got, _ = s.PendingVerdicts(ctx, a, store.PendingQuery{ServerID: srv, Now: now, DeliveredBefore: now.Add(-store.PendingResend)})
	if len(got) != 3 {
		t.Fatalf("after delivery: %d", len(got))
	}
	if v, _ := s.GetVerdict(ctx, a, want[0]); !v.DeliveredAt.Equal(now) {
		t.Fatal("delivered_at")
	}
}

func testAcksAndBans(t *testing.T, s store.Store) {
	a := newTenant(t, s, "A")
	srv, exec, player := uuid(), uuid(), uuid()
	ban := verdict(a, srv, player, pb.Action_ACTION_BAN, t0)
	shadowBan := verdict(a, srv, player, pb.Action_ACTION_BAN, t0)
	shadowBan.Shadow = true
	kick := verdict(a, srv, player, pb.Action_ACTION_KICK, t0)
	for _, v := range []*store.Verdict{ban, shadowBan, kick} {
		_, err := s.UpsertVerdict(ctx, v)
		check(t, err)
	}
	r, err := s.ApplyAck(ctx, store.Ack{TenantID: a, ServerID: exec, VerdictID: ban.ID, Executed: false, Note: "offline", At: t0.Add(time.Second)})
	check(t, err)
	if r.BanCreated || r.Verdict.Executed || r.Verdict.AckNote != "offline" {
		t.Fatalf("non-executed ack: %+v", r)
	}
	r, err = s.ApplyAck(ctx, store.Ack{TenantID: a, ServerID: exec, VerdictID: ban.ID, Executed: true, At: t0.Add(time.Minute)})
	check(t, err)
	if !r.BanCreated || !r.Verdict.Executed || r.Verdict.AckNote != "offline" || !r.Verdict.AckedAt.Equal(t0.Add(time.Second)) {
		t.Fatalf("executed ack: %+v %+v", r, r.Verdict)
	}
	r, _ = s.ApplyAck(ctx, store.Ack{TenantID: a, ServerID: exec, VerdictID: ban.ID, Executed: false, At: t0.Add(time.Hour)})
	if r.BanCreated || !r.Verdict.Executed {
		t.Fatal("executed must be sticky and the ban created once")
	}
	if r, _ := s.ApplyAck(ctx, store.Ack{TenantID: a, ServerID: exec, VerdictID: shadowBan.ID, Executed: true}); r.BanCreated {
		t.Fatal("shadow BAN created a ban row")
	}
	if r, _ := s.ApplyAck(ctx, store.Ack{TenantID: a, ServerID: exec, VerdictID: kick.ID, Executed: true}); r.BanCreated {
		t.Fatal("KICK created a ban row")
	}
	_, err = s.ApplyAck(ctx, store.Ack{TenantID: newTenant(t, s, "B"), VerdictID: ban.ID, Executed: true})
	wantErr(t, err, store.ErrNotFound)

	b, err := s.GetBan(ctx, a, ban.ID)
	check(t, err)
	if !b.Active || b.ServerID != exec || b.PlayerUUID != player || b.UnbanState != store.UnbanNone || b.Reason != ban.Reason {
		t.Fatalf("ban %+v", b)
	}
	_, err = s.GetBan(ctx, a, shadowBan.ID)
	wantErr(t, err, store.ErrNotFound)
	yes := true
	if list, _, _ := s.ListBans(ctx, a, store.BanFilter{Active: &yes, PlayerUUID: player}, store.Page{}); len(list) != 1 {
		t.Fatal("list active bans")
	}

	unban := verdict(a, exec, player, pb.Action_ACTION_UNBAN, t0.Add(2*time.Hour))
	unban.Supersedes = ban.ID
	_, err = s.UpsertVerdict(ctx, unban)
	check(t, err)
	check(t, s.OverturnBan(ctx, a, ban.ID, store.BanOverturn{By: "user:alice", Note: "false positive", UnbanVerdictID: unban.ID, At: t0.Add(2 * time.Hour)}))
	wantErr(t, s.OverturnBan(ctx, a, ban.ID, store.BanOverturn{By: "user:bob"}), store.ErrConflict)
	b, _ = s.GetBan(ctx, a, ban.ID)
	if b.Active || b.UnbanState != store.UnbanPending || b.OverturnedBy != "user:alice" || b.UnbanVerdictID != unban.ID {
		t.Fatalf("overturned %+v", b)
	}
	no := false
	if list, _, _ := s.ListBans(ctx, a, store.BanFilter{Active: &no}, store.Page{}); len(list) != 1 {
		t.Fatal("list inactive")
	}
	r, err = s.ApplyAck(ctx, store.Ack{TenantID: a, ServerID: exec, VerdictID: unban.ID, Executed: true})
	check(t, err)
	if !r.UnbanDone {
		t.Fatal("unban not completed")
	}
	if b, _ := s.GetBan(ctx, a, ban.ID); b.UnbanState != store.UnbanDone {
		t.Fatal("unban state")
	}
}

func testAppeals(t *testing.T, s store.Store) {
	a := newTenant(t, s, "A")
	player := uuid()
	v := verdict(a, uuid(), player, pb.Action_ACTION_BAN, t0)
	_, err := s.UpsertVerdict(ctx, v)
	check(t, err)
	ap := &store.Appeal{TenantID: a, VerdictID: v.ID, PlayerUUID: player, Message: "I was lagging", Contact: "me@example.org", CreatedAt: t0}
	check(t, s.CreateAppeal(ctx, ap, store.DefaultAppealLimits))
	if ap.ID == "" || ap.Status != store.AppealOpen {
		t.Fatalf("appeal %+v", ap)
	}
	wantErr(t, s.CreateAppeal(ctx, &store.Appeal{TenantID: a, VerdictID: v.ID, PlayerUUID: player, Message: "again", CreatedAt: t0}, store.DefaultAppealLimits), store.ErrLimitExceeded)
	got, err := s.DecideAppeal(ctx, a, ap.ID, store.AppealDenied, "user:alice", "no", t0.Add(time.Hour))
	check(t, err)
	if got.Status != store.AppealDenied || got.DecidedBy != "user:alice" || !got.DecidedAt.Equal(t0.Add(time.Hour)) {
		t.Fatalf("decided %+v", got)
	}
	_, err = s.DecideAppeal(ctx, a, ap.ID, store.AppealAccepted, "user:bob", "", t0)
	wantErr(t, err, store.ErrConflict)
	_, err = s.DecideAppeal(ctx, a, uuid(), store.AppealAccepted, "user:bob", "", t0)
	wantErr(t, err, store.ErrNotFound)
	for i := 0; i < 2; i++ {
		x := &store.Appeal{TenantID: a, VerdictID: v.ID, PlayerUUID: player, Message: "m", CreatedAt: t0.Add(time.Duration(i+1) * time.Minute)}
		check(t, s.CreateAppeal(ctx, x, store.DefaultAppealLimits))
		_, err := s.DecideAppeal(ctx, a, x.ID, store.AppealDenied, "user:alice", "", t0.Add(2*time.Hour))
		check(t, err)
	}
	wantErr(t, s.CreateAppeal(ctx, &store.Appeal{TenantID: a, VerdictID: v.ID, PlayerUUID: player, Message: "4th"}, store.DefaultAppealLimits), store.ErrLimitExceeded)
	v2 := verdict(a, uuid(), player, pb.Action_ACTION_BAN, t0)
	_, _ = s.UpsertVerdict(ctx, v2)
	tight := store.AppealLimits{OpenPerVerdict: 1, TotalPerVerdict: 3, PerTenantPerDay: 3}
	wantErr(t, s.CreateAppeal(ctx, &store.Appeal{TenantID: a, VerdictID: v2.ID, PlayerUUID: player, Message: "m", CreatedAt: t0.Add(time.Hour)}, tight), store.ErrLimitExceeded)
	check(t, s.CreateAppeal(ctx, &store.Appeal{TenantID: a, VerdictID: v2.ID, PlayerUUID: player, Message: "m", CreatedAt: t0.Add(25 * time.Hour)}, tight))
	wantErr(t, s.CreateAppeal(ctx, &store.Appeal{TenantID: newTenant(t, s, "B"), VerdictID: v.ID, Message: "x"}, store.DefaultAppealLimits), store.ErrNotFound)

	list, _, err := s.ListAppeals(ctx, a, store.AppealFilter{VerdictID: v.ID}, store.Page{})
	check(t, err)
	if len(list) != 3 {
		t.Fatalf("appeals for verdict: %d", len(list))
	}
	if open, _, _ := s.ListAppeals(ctx, a, store.AppealFilter{Status: store.AppealOpen}, store.Page{}); len(open) != 1 {
		t.Fatal("open filter")
	}
	n, err := s.PurgeAppeals(ctx, a, t0.Add(90*time.Second), t0.Add(90*time.Minute))
	check(t, err)
	if n != 2 {
		t.Fatalf("purged %d", n)
	}
	rest, _, _ := s.ListAppeals(ctx, a, store.AppealFilter{}, store.Page{})
	for _, r := range rest {
		if r.Contact != "" && !r.DecidedAt.IsZero() && r.DecidedAt.Before(t0.Add(90*time.Minute)) {
			t.Fatal("contact not cleared")
		}
	}
}

func testLabels(t *testing.T, s store.Store) {
	a := newTenant(t, s, "A")
	player, other := uuid(), uuid()
	v := verdict(a, uuid(), player, pb.Action_ACTION_BAN, t0)
	_, _ = s.UpsertVerdict(ctx, v)
	check(t, s.InsertLabel(ctx, &store.Label{TenantID: a, PlayerUUID: player, VerdictID: v.ID, Label: store.LabelCheat, Source: store.SourceConfirmed,
		WindowStart: t0.Add(-time.Hour), WindowEnd: t0, CreatedAt: t0}))
	check(t, s.InsertLabel(ctx, &store.Label{TenantID: a, PlayerUUID: other, Label: store.LabelLegit, Source: store.SourceManual,
		WindowStart: t0, WindowEnd: t0.Add(time.Hour), CreatedAt: t0.Add(time.Second)}))
	if c, err := s.HasLegitCover(ctx, a, other, t0.Add(30*time.Minute), t0.Add(2*time.Hour)); err != nil || !c {
		t.Fatalf("overlapping legit label: %v %v", c, err)
	}
	if c, _ := s.HasLegitCover(ctx, a, other, t0.Add(2*time.Hour), t0.Add(3*time.Hour)); c {
		t.Fatal("non-overlapping window covered")
	}
	if c, _ := s.HasLegitCover(ctx, a, player, t0.Add(-time.Hour), t0); c {
		t.Fatal("cheat label counted as legit")
	}
	check(t, s.SetVerdictStatus(ctx, a, v.ID, store.StatusOverturned))
	if c, _ := s.HasLegitCover(ctx, a, player, t0.Add(-time.Minute), t0.Add(time.Minute)); !c {
		t.Fatal("overturned verdict must cover")
	}
	ex, next, err := s.ExportLabels(ctx, a, t0.Add(-time.Hour), store.Page{})
	check(t, err)
	if len(ex) != 2 || next != "" || ex[0].VerdictID != v.ID || ex[0].Action != pb.Action_ACTION_BAN || len(ex[0].Checks) != 2 || len(ex[0].Evidence) == 0 || ex[1].Evidence != nil {
		t.Fatalf("export %+v", ex)
	}
	check(t, s.BeginErasure(ctx, a, other, t0))
	ex, _, _ = s.ExportLabels(ctx, a, time.Time{}, store.Page{})
	if len(ex) != 1 || ex[0].PlayerUUID != player {
		t.Fatal("erased subject exported")
	}
	page1, next, _ := s.ExportLabels(ctx, a, time.Time{}, store.Page{Limit: 1})
	if len(page1) != 1 || next == "" {
		t.Fatal("export paging")
	}
	if n, _ := s.PurgeLabels(ctx, a, t0.Add(time.Millisecond)); n != 1 {
		t.Fatalf("purge labels %d", n)
	}
}

// A staff decision wins: a label source never changes a verdict staff decided, staff may change one a
// label decided. ReplaceLabel takes over only labels of the given sources.
func testVerdictDecisions(t *testing.T, s store.Store) {
	a, b := newTenant(t, s, "A"), newTenant(t, s, "B")
	player := uuid()
	v := verdict(a, uuid(), player, pb.Action_ACTION_ALERT, t0)
	staff := verdict(a, uuid(), player, pb.Action_ACTION_BAN, t0)
	for _, x := range []*store.Verdict{v, staff} {
		_, err := s.UpsertVerdict(ctx, x)
		check(t, err)
	}
	if got, _ := s.GetVerdict(ctx, a, v.ID); got.DecidedBy != "" {
		t.Fatalf("new verdict decided by %q", got.DecidedBy)
	}
	check(t, s.DecideVerdict(ctx, a, v.ID, store.StatusConfirmed, store.DecidedByLiteBans, store.StatusOpen))
	if got, _ := s.GetVerdict(ctx, a, v.ID); got.Status != store.StatusConfirmed || got.DecidedBy != store.DecidedByLiteBans {
		t.Fatalf("after the label: %s by %q", got.Status, got.DecidedBy)
	}
	wantErr(t, s.DecideVerdict(ctx, a, v.ID, store.StatusConfirmed, store.DecidedByLiteBans, store.StatusOverturned), store.ErrConflict)
	check(t, s.DecideVerdict(ctx, a, v.ID, store.StatusOverturned, store.DecidedByStaff))
	wantErr(t, s.DecideVerdict(ctx, a, v.ID, store.StatusConfirmed, store.DecidedByLiteBans), store.ErrConflict)
	wantErr(t, s.DecideVerdict(ctx, a, v.ID, store.StatusOverturned, store.DecidedByLiteBans), store.ErrConflict)
	if got, _ := s.GetVerdict(ctx, a, v.ID); got.Status != store.StatusOverturned || got.DecidedBy != store.DecidedByStaff {
		t.Fatalf("staff decision replaced: %s by %q", got.Status, got.DecidedBy)
	}
	check(t, s.DecideVerdict(ctx, a, staff.ID, store.StatusConfirmed, store.DecidedByStaff, store.StatusOpen))
	wantErr(t, s.DecideVerdict(ctx, a, staff.ID, store.StatusOverturned, store.DecidedByLiteBans), store.ErrConflict)
	wantErr(t, s.DecideVerdict(ctx, b, staff.ID, store.StatusOverturned, store.DecidedByStaff), store.ErrNotFound)
	// The gateway's expiry keeps the decision column.
	check(t, s.SetVerdictStatus(ctx, a, staff.ID, store.StatusConfirmed))
	if got, _ := s.GetVerdict(ctx, a, staff.ID); got.DecidedBy != store.DecidedByStaff {
		t.Fatalf("decided by %q", got.DecidedBy)
	}

	l := &store.Label{ID: uuid(), TenantID: a, PlayerUUID: player, VerdictID: v.ID, Label: store.LabelCheat, Source: store.SourceLiteBans,
		WindowStart: t0.Add(-time.Hour), WindowEnd: t0, CreatedAt: t0}
	check(t, s.InsertLabel(ctx, l))
	wantErr(t, s.InsertLabel(ctx, l), store.ErrConflict)
	took := *l
	took.Source, took.CreatedAt = store.SourceConfirmed, t0.Add(time.Minute)
	wantErr(t, s.ReplaceLabel(ctx, &took, store.SourceOverturned), store.ErrConflict)
	check(t, s.ReplaceLabel(ctx, &took, store.SourceLiteBans, store.SourceLiteBansUnflagged))
	again := *l
	wantErr(t, s.ReplaceLabel(ctx, &again, store.SourceLiteBans), store.ErrConflict) // now a staff label
	other := took
	other.TenantID = b
	wantErr(t, s.ReplaceLabel(ctx, &other, store.SourceConfirmed), store.ErrConflict) // another tenant's label id
	fresh := &store.Label{TenantID: a, PlayerUUID: player, Label: store.LabelLegit, Source: store.SourceManual, WindowStart: t0, WindowEnd: t0}
	check(t, s.ReplaceLabel(ctx, fresh, store.SourceLiteBans))
	ex, _, _ := s.ExportLabels(ctx, a, time.Time{}, store.Page{})
	if len(ex) != 2 || ex[0].ID != l.ID || ex[0].Source != store.SourceConfirmed || !ex[0].CreatedAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("labels after the take-over: %+v", ex)
	}
	// DeletePlayerLabels: by player, value, source and window end.
	lb := func(label, source string, end time.Time) {
		check(t, s.InsertLabel(ctx, &store.Label{TenantID: a, PlayerUUID: player, Label: label, Source: source, WindowStart: end.Add(-time.Hour), WindowEnd: end}))
	}
	lb(store.LabelCheat, store.SourceLiteBans, t0.Add(-2*time.Hour))
	lb(store.LabelCheat, store.SourceLiteBans, t0.Add(-8*24*time.Hour)) // before the range
	lb(store.LabelLegit, store.SourceLiteBans, t0.Add(-2*time.Hour))    // other value
	lb(store.LabelCheat, store.SourceLiteBansUnflagged, t0)             // other source
	if n, err := s.DeletePlayerLabels(ctx, b, player, store.LabelCheat, store.SourceLiteBans, t0.Add(-7*24*time.Hour), t0); err != nil || n != 0 {
		t.Fatalf("other tenant deleted labels: %d %v", n, err)
	}
	if n, err := s.DeletePlayerLabels(ctx, a, player, store.LabelCheat, store.SourceLiteBans, t0.Add(-7*24*time.Hour), t0); err != nil || n != 1 {
		t.Fatalf("deleted %d %v", n, err)
	}
	if n, err := s.DeletePlayerLabels(ctx, a, player, store.LabelCheat, store.SourceLiteBansUnflagged, t0, t0); err != nil || n != 1 {
		t.Fatalf("deleted unflagged %d %v", n, err)
	}
	if ex, _, _ := s.ExportLabels(ctx, a, time.Time{}, store.Page{}); len(ex) != 4 {
		t.Fatalf("labels left %d", len(ex))
	}
	// HasPlayerLabel: the player's label of that value and source over exactly that window.
	unlabelled := uuid()
	w0, w1 := t0.Add(-2*time.Hour), t0
	check(t, s.InsertLabel(ctx, &store.Label{TenantID: a, PlayerUUID: player, Label: store.LabelCheat, Source: store.SourceLiteBansUnflagged,
		WindowStart: w0, WindowEnd: w1}))
	for _, c := range []struct {
		name                          string
		tenant, player, label, source string
		from, to                      time.Time
		want                          bool
	}{
		{"identical", a, player, store.LabelCheat, store.SourceLiteBansUnflagged, w0, w1, true},
		{"other tenant", b, player, store.LabelCheat, store.SourceLiteBansUnflagged, w0, w1, false},
		{"other player", a, unlabelled, store.LabelCheat, store.SourceLiteBansUnflagged, w0, w1, false},
		{"other value", a, player, store.LabelLegit, store.SourceLiteBansUnflagged, w0, w1, false},
		{"other source", a, player, store.LabelCheat, store.SourceLiteBans, w0, w1, false},
		{"later start", a, player, store.LabelCheat, store.SourceLiteBansUnflagged, w0.Add(time.Microsecond), w1, false},
		{"earlier end", a, player, store.LabelCheat, store.SourceLiteBansUnflagged, w0, w1.Add(-time.Microsecond), false},
	} {
		if got, err := s.HasPlayerLabel(ctx, c.tenant, c.player, c.label, c.source, c.from, c.to); err != nil || got != c.want {
			t.Errorf("HasPlayerLabel %s: %v %v", c.name, got, err)
		}
	}
}

func moderation(tenant, entry, kind, player string, start time.Time) *store.ModerationLabel {
	label := store.LabelCheat
	if kind == store.ModerationBanRemoved {
		label = store.LabelLegit
	}
	return &store.ModerationLabel{TenantID: tenant, Source: "litebans", EntryID: entry, Kind: kind, Label: label, PlayerUUID: player,
		BanStart: start, Permanent: true, Executor: store.ExecutorStaff, ReceivedAt: start}
}

func testModerationLabels(t *testing.T, s store.Store) {
	a, b := newTenant(t, s, "A"), newTenant(t, s, "B")
	player := uuid()
	m := moderation(a, "4521", store.ModerationBanAdded, player, t0)
	got, created, err := s.RecordModerationLabel(ctx, m)
	check(t, err)
	if !created || got.EntryID != "4521" || got.Label != store.LabelCheat || !got.BanStart.Equal(t0) || !got.RemovedAt.IsZero() ||
		!got.Permanent || got.Executor != store.ExecutorStaff || !got.AppliedAt.IsZero() || got.Verdicts != 0 {
		t.Fatalf("recorded %+v (created %v)", got, created)
	}
	dup := *m
	dup.ReceivedAt, dup.Permanent = t0.Add(time.Hour), false
	got, created, err = s.RecordModerationLabel(ctx, &dup)
	check(t, err)
	if created || !got.ReceivedAt.Equal(t0) || !got.Permanent {
		t.Fatalf("a duplicate must keep the first row: %+v %v", got, created)
	}
	// Same entry, other kind; same entry id in another tenant.
	rm := moderation(a, "4521", store.ModerationBanRemoved, player, t0)
	rm.RemovedAt = t0.Add(time.Hour)
	if _, created, err := s.RecordModerationLabel(ctx, rm); err != nil || !created {
		t.Fatalf("removal: %v %v", created, err)
	}
	if _, created, err := s.RecordModerationLabel(ctx, moderation(b, "4521", store.ModerationBanAdded, player, t0)); err != nil || !created {
		t.Fatalf("other tenant: %v %v", created, err)
	}
	// The same entry id and kind in another network of the tenant (with its own LiteBans database) is
	// another entry, here of another player.
	other := uuid()
	nb := moderation(a, "4521", store.ModerationBanAdded, other, t0)
	nb.NetworkID = "net-b"
	if got, created, err := s.RecordModerationLabel(ctx, nb); err != nil || !created || got.NetworkID != "net-b" || got.PlayerUUID != other {
		t.Fatalf("other network: %+v %v %v", got, created, err)
	}
	check(t, s.MarkModerationLabelApplied(ctx, a, "", "litebans", "4521", store.ModerationBanAdded, 3, t0.Add(time.Minute)))
	got, err = s.GetModerationLabel(ctx, a, "", "litebans", "4521", store.ModerationBanAdded)
	check(t, err)
	if !got.AppliedAt.Equal(t0.Add(time.Minute)) || got.Verdicts != 3 || got.NetworkID != "" || got.PlayerUUID != player {
		t.Fatalf("applied %+v", got)
	}
	if got, err := s.GetModerationLabel(ctx, a, "net-b", "litebans", "4521", store.ModerationBanAdded); err != nil || got.PlayerUUID != other ||
		!got.AppliedAt.IsZero() {
		t.Fatalf("other network's row %+v %v", got, err)
	}
	_, err = s.GetModerationLabel(ctx, a, "net-b", "litebans", "4521", store.ModerationBanRemoved)
	wantErr(t, err, store.ErrNotFound)
	if got, _ := s.GetModerationLabel(ctx, a, "", "litebans", "4521", store.ModerationBanRemoved); !got.RemovedAt.Equal(t0.Add(time.Hour)) || !got.AppliedAt.IsZero() {
		t.Fatalf("removal row %+v", got)
	}
	_, err = s.GetModerationLabel(ctx, a, "", "litebans", "9", store.ModerationBanAdded)
	wantErr(t, err, store.ErrNotFound)
	wantErr(t, s.MarkModerationLabelApplied(ctx, a, "", "litebans", "9", store.ModerationBanAdded, 0, t0), store.ErrNotFound)
	if got, _ := s.GetModerationLabel(ctx, b, "", "litebans", "4521", store.ModerationBanAdded); !got.AppliedAt.IsZero() {
		t.Fatal("other tenant's row marked applied")
	}
	if n, _ := s.PurgeModerationLabels(ctx, a, t0.Add(time.Second)); n != 3 {
		t.Fatalf("purged %d", n)
	}
	if _, err := s.GetModerationLabel(ctx, b, "", "litebans", "4521", store.ModerationBanAdded); err != nil {
		t.Fatal("other tenant's row purged")
	}
}

func testModerationAgreement(t *testing.T, s store.Store) {
	a, b := newTenant(t, s, "A"), newTenant(t, s, "B")
	day := 24 * time.Hour
	lookback := 7 * day
	flagged, missed, lifted, late, early, wouldBan, otherNet := uuid(), uuid(), uuid(), uuid(), uuid(), uuid(), uuid()
	srv := uuid()
	add := func(tenant, player string, action pb.Action, at time.Time, shadow bool) {
		v := verdict(tenant, srv, player, action, at)
		v.Shadow = shadow
		_, err := s.UpsertVerdict(ctx, v)
		check(t, err)
	}
	// flagged: ALERT 3 d and a shadow KICK 1 h before the ban; a corrective UNBAN and a verdict after
	// the ban do not count.
	ban1 := t0.Add(-2 * day)
	add(a, flagged, pb.Action_ACTION_ALERT, ban1.Add(-3*day), false)
	add(a, flagged, pb.Action_ACTION_KICK, ban1.Add(-time.Hour), true)
	add(a, flagged, pb.Action_ACTION_UNBAN, ban1.Add(-time.Minute), false)
	add(a, flagged, pb.Action_ACTION_BAN, ban1.Add(time.Hour), false)
	// early: a BAN 8 d before the ban (outside the lookback).
	ban2 := t0.Add(-day)
	add(a, early, pb.Action_ACTION_BAN, ban2.Add(-8*day), false)
	// wouldBan: a BAN 2 d ago, never banned in LiteBans.
	add(a, wouldBan, pb.Action_ACTION_BAN, t0.Add(-2*day), true)
	// Tenant B's verdict of the missed player does not count for tenant A.
	add(b, missed, pb.Action_ACTION_BAN, ban2.Add(-time.Hour), false)
	for _, m := range []*store.ModerationLabel{
		moderation(a, "1", store.ModerationBanAdded, flagged, ban1),
		moderation(a, "2", store.ModerationBanAdded, missed, ban2),
		moderation(a, "3", store.ModerationBanAdded, lifted, ban2),
		moderation(a, "5", store.ModerationBanAdded, early, ban2),
		moderation(a, "6", store.ModerationBanAdded, late, t0.Add(-40*day)), // before the period
	} {
		_, _, err := s.RecordModerationLabel(ctx, m)
		check(t, err)
	}
	add(a, lifted, pb.Action_ACTION_BAN, ban2.Add(-time.Hour), false)
	rm := moderation(a, "3", store.ModerationBanRemoved, lifted, ban2)
	rm.RemovedAt = t0.Add(-time.Hour)
	_, _, err := s.RecordModerationLabel(ctx, rm)
	check(t, err)
	check(t, s.MarkModerationLabelApplied(ctx, a, "", "litebans", "3", store.ModerationBanRemoved, 1, t0))
	// A removal without a known time counts by when it was received.
	old := moderation(a, "7", store.ModerationBanRemoved, late, t0.Add(-40*day))
	old.ReceivedAt = t0.Add(-3 * day)
	_, _, err = s.RecordModerationLabel(ctx, old)
	check(t, err)
	// Network net-b runs its own LiteBans database: its ban #3 is not lifted by the removal of #3 above,
	// and its removals of #1 and #2 (received before the period) do not lift the bans #1 and #2 above,
	// even where they name the same player (missed, banned in both networks).
	nb := moderation(a, "3", store.ModerationBanAdded, otherNet, ban2)
	nbRm := moderation(a, "1", store.ModerationBanRemoved, otherNet, ban1)
	nbRm.ReceivedAt = t0.Add(-40 * day)
	nbSame := moderation(a, "2", store.ModerationBanRemoved, missed, ban2)
	nbSame.ReceivedAt = t0.Add(-40 * day)
	for _, m := range []*store.ModerationLabel{nb, nbRm, nbSame} {
		m.NetworkID = "net-b"
		_, _, err := s.RecordModerationLabel(ctx, m)
		check(t, err)
	}
	// A removal of entry #5 naming another player (two databases behind one network id) does not lift
	// early's ban #5.
	stray := moderation(a, "5", store.ModerationBanRemoved, uuid(), ban2)
	stray.ReceivedAt = t0.Add(-40 * day)
	_, _, err = s.RecordModerationLabel(ctx, stray)
	check(t, err)

	got, err := s.ModerationAgreement(ctx, a, t0.Add(-30*day), t0, lookback)
	check(t, err)
	if len(got.Bans) != 4 {
		t.Fatalf("bans %+v", got.Bans)
	}
	byPlayer := map[string]store.ModerationBan{}
	for _, b := range got.Bans {
		byPlayer[b.PlayerUUID] = b
	}
	if f := byPlayer[flagged]; f.TopAction != pb.Action_ACTION_KICK || !f.FirstVerdict.Equal(ban1.Add(-3*day)) || !f.BanStart.Equal(ban1) {
		t.Fatalf("flagged %+v", f)
	}
	if m, ok := byPlayer[missed]; !ok || m.TopAction != pb.Action_ACTION_UNSPECIFIED || !m.FirstVerdict.IsZero() {
		t.Fatalf("missed %+v %v", m, ok)
	}
	if e := byPlayer[early]; e.TopAction != pb.Action_ACTION_UNSPECIFIED {
		t.Fatalf("a verdict before the lookback counted: %+v", e)
	}
	if _, ok := byPlayer[lifted]; ok {
		t.Fatal("a ban lifted as wrong counted as a cheat ban")
	}
	if o, ok := byPlayer[otherNet]; !ok || o.TopAction != pb.Action_ACTION_UNSPECIFIED {
		t.Fatalf("another network's ban with a lifted entry id: %+v %v", o, ok)
	}
	if got.Bans[0].PlayerUUID != flagged {
		t.Fatalf("not oldest first: %+v", got.Bans)
	}
	// KICK/BAN players of the period: flagged (banned 1 h after the KICK), early (banned 8 d after its
	// BAN, past the lookback), wouldBan (never banned) and lifted (its ban was lifted as wrong).
	if got.WouldAct != 4 || got.WouldActBanned != 1 {
		t.Fatalf("would act %d banned %d", got.WouldAct, got.WouldActBanned)
	}
	if got.Overturns != 2 || got.VerdictsOverturned != 1 {
		t.Fatalf("overturns %d verdicts %d", got.Overturns, got.VerdictsOverturned)
	}
	week, err := s.ModerationAgreement(ctx, a, t0.Add(-7*day), t0, lookback)
	check(t, err)
	if len(week.Bans) != 4 || week.Overturns != 2 || week.WouldAct != 3 || week.WouldActBanned != 1 {
		t.Fatalf("7 d %+v", week)
	}
	none, err := s.ModerationAgreement(ctx, b, t0.Add(-30*day), t0, lookback)
	check(t, err)
	if len(none.Bans) != 0 || none.WouldAct != 1 || none.WouldActBanned != 0 || none.Overturns != 0 {
		t.Fatalf("tenant B %+v", none)
	}
}

func testClips(t *testing.T, s store.Store) {
	a, b := newTenant(t, s, "A"), newTenant(t, s, "B")
	player, target := uuid(), uuid()
	c := &store.Clip{ID: uuid(), TenantID: a, ServerID: uuid(), PlayerUUID: player, StartUs: 1, EndUs: 25_000_000, Codec: store.ClipCodecZstd,
		Data: []byte("zstd"), Subjects: []string{target}, CreatedAt: t0}
	check(t, s.SaveClip(ctx, c))
	wantErr(t, s.SaveClip(ctx, c), store.ErrConflict)
	got, err := s.GetClip(ctx, a, c.ID)
	check(t, err)
	if string(got.Data) != "zstd" || len(got.Subjects) != 1 || got.Subjects[0] != target || got.EndUs != 25_000_000 || got.Codec != 1 {
		t.Fatalf("clip %+v", got)
	}
	_, err = s.GetClip(ctx, b, c.ID)
	wantErr(t, err, store.ErrNotFound)
	wantErr(t, s.DeleteClip(ctx, b, c.ID), store.ErrNotFound)
	check(t, s.DeleteClip(ctx, a, c.ID))
	wantErr(t, s.DeleteClip(ctx, a, c.ID), store.ErrNotFound)

	// Retention: four old clips; three are protected by an active ban, an open appeal and a label.
	mkClip := func() string {
		id := uuid()
		check(t, s.SaveClip(ctx, &store.Clip{ID: id, TenantID: a, ServerID: "s", PlayerUUID: player, Codec: 1, Data: []byte{1}, CreatedAt: t0}))
		return id
	}
	banned, appealed, labelled, free := mkClip(), mkClip(), mkClip(), mkClip()
	mkVerdict := func(clip string) *store.Verdict {
		v := verdict(a, "s", player, pb.Action_ACTION_BAN, t0)
		v.ClipIDs = []string{clip}
		_, err := s.UpsertVerdict(ctx, v)
		check(t, err)
		return v
	}
	vb := mkVerdict(banned)
	_, err = s.ApplyAck(ctx, store.Ack{TenantID: a, ServerID: "s", VerdictID: vb.ID, Executed: true})
	check(t, err)
	va := mkVerdict(appealed)
	check(t, s.CreateAppeal(ctx, &store.Appeal{TenantID: a, VerdictID: va.ID, PlayerUUID: player, Message: "m"}, store.DefaultAppealLimits))
	vl := mkVerdict(labelled)
	check(t, s.InsertLabel(ctx, &store.Label{TenantID: a, PlayerUUID: player, VerdictID: vl.ID, Label: store.LabelCheat, Source: store.SourceConfirmed, WindowStart: t0, WindowEnd: t0}))
	mkVerdict(free)
	n, err := s.PurgeClips(ctx, a, t0.Add(time.Hour))
	check(t, err)
	if n != 1 {
		t.Fatalf("purged %d clips", n)
	}
	for _, id := range []string{banned, appealed, labelled} {
		if _, err := s.GetClip(ctx, a, id); err != nil {
			t.Fatalf("protected clip deleted: %v", err)
		}
	}
	_, err = s.GetClip(ctx, a, free)
	wantErr(t, err, store.ErrNotFound)
}

func testAPIKeys(t *testing.T, s store.Store) {
	a, b := newTenant(t, s, "A"), newTenant(t, s, "B")
	id, secret, _ := identity.NewAPIKey()
	check(t, s.CreateAPIKey(ctx, &store.APIKey{ID: id, TenantID: a, Name: "ci", KeyHash: identity.HashSecret(secret.Reveal()),
		Scopes: []string{store.ScopeRead, store.ScopeVerdictsWrite}, CreatedAt: t0}))
	wantErr(t, s.CreateAPIKey(ctx, &store.APIKey{ID: id, TenantID: a, KeyHash: []byte("x")}), store.ErrConflict)
	k, err := s.VerifyAPIKey(ctx, id, secret, t0.Add(time.Minute))
	check(t, err)
	if k.TenantID != a || !k.HasScope(store.ScopeVerdictsWrite) || k.HasScope(store.ScopeErase) || !k.LastUsedAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("key %+v", k)
	}
	if k, _ := s.VerifyAPIKey(ctx, id, secret, t0.Add(time.Minute+time.Second)); !k.LastUsedAt.Equal(t0.Add(time.Minute)) {
		t.Fatal("last_used_at must be throttled to once a minute")
	}
	_, err = s.VerifyAPIKey(ctx, id, identity.Secret("wrong"), t0)
	wantErr(t, err, store.ErrNotFound)
	_, err = s.VerifyAPIKey(ctx, "unknown", secret, t0)
	wantErr(t, err, store.ErrNotFound)
	id2, secret2, _ := identity.NewAPIKey()
	check(t, s.CreateAPIKey(ctx, &store.APIKey{ID: id2, TenantID: a, KeyHash: identity.HashSecret(secret2.Reveal()), CreatedAt: t0.Add(time.Second)}))
	keys, err := s.ListAPIKeys(ctx, a)
	check(t, err)
	if len(keys) != 2 || keys[0].ID != id2 || !keys[0].HasScope(store.ScopeRead) {
		t.Fatalf("keys %+v", keys)
	}
	wantErr(t, s.RevokeAPIKey(ctx, b, id, t0), store.ErrNotFound)
	check(t, s.RevokeAPIKey(ctx, a, id, t0))
	_, err = s.VerifyAPIKey(ctx, id, secret, t0)
	wantErr(t, err, store.ErrNotFound)
}

func testReputation(t *testing.T, s store.Store) {
	a, b, c := newTenant(t, s, "A"), newTenant(t, s, "B"), newTenant(t, s, "C")
	player := uuid()
	for _, x := range []store.ReputationContrib{
		{TenantID: a, PlayerUUID: player, VerdictID: "v1", Weight: 1, CreatedAt: t0},
		{TenantID: b, PlayerUUID: player, VerdictID: "v2", Weight: 1, CreatedAt: t0},
		{TenantID: b, PlayerUUID: player, VerdictID: "v3", Weight: 0.5, CreatedAt: t0.Add(time.Hour)},
		{TenantID: b, PlayerUUID: player, VerdictID: "v3", Weight: 0.5, CreatedAt: t0.Add(time.Hour)},
		{TenantID: c, PlayerUUID: uuid(), VerdictID: "v4", Weight: 1, CreatedAt: t0},
	} {
		check(t, s.AddReputationContrib(ctx, x))
	}
	rep, err := s.PlayerReputation(ctx, c, player)
	check(t, err)
	if len(rep) != 2 {
		t.Fatalf("reputation %+v", rep)
	}
	for _, r := range rep {
		if r.TenantID == b && (r.Weight != 1.5 || r.Contributions != 2 || !r.Latest.Equal(t0.Add(time.Hour))) {
			t.Fatalf("aggregate %+v", r)
		}
	}
	if rep, _ := s.PlayerReputation(ctx, a, player); len(rep) != 1 || rep[0].TenantID != b {
		t.Fatal("requesting tenant must be excluded")
	}
	if n, _ := s.RemoveReputationContrib(ctx, b, "v3"); n != 1 {
		t.Fatal("remove")
	}
	if n, _ := s.RemoveReputationContrib(ctx, a, "v2"); n != 0 {
		t.Fatal("removed another tenant's contribution")
	}
	check(t, s.UpsertPlayer(ctx, a, uuid(), "p1", "s", t0))
	check(t, s.UpsertPlayer(ctx, a, uuid(), "p2", "s", t0))
	ti, err := s.TrustInputs(ctx, a)
	check(t, err)
	if ti.Plan != store.PlanFree || ti.DistinctPlayers != 2 || ti.OptIn || !ti.CreatedAt.Equal(t0) {
		t.Fatalf("trust %+v", ti)
	}
}

func testUsage(t *testing.T, s store.Store) {
	a, b := newTenant(t, s, "A"), newTenant(t, s, "B")
	check(t, s.RecordPeakPlayers(ctx, a, t0, 10))
	check(t, s.RecordPeakPlayers(ctx, a, t0.Add(3*time.Hour), 7))
	check(t, s.RecordPeakPlayers(ctx, a, t0.Add(6*time.Hour), 12))
	check(t, s.RecordPeakPlayers(ctx, a, t0.Add(24*time.Hour), 3))
	check(t, s.RecordPeakPlayers(ctx, b, t0, 99))
	days, err := s.ListUsage(ctx, a, t0.Add(-48*time.Hour))
	check(t, err)
	if len(days) != 2 || days[0].PeakPlayers != 12 || days[1].PeakPlayers != 3 || days[0].Day.Hour() != 0 {
		t.Fatalf("usage %+v", days)
	}
	if n, _ := s.PurgeUsage(ctx, a, t0.Add(24*time.Hour)); n != 1 {
		t.Fatal("purge usage")
	}
}

func hist(us ...int64) store.ProbeHistogram {
	var h store.ProbeHistogram
	for _, v := range us {
		h.Observe(v)
	}
	return h
}

func testProbeStats(t *testing.T, s store.Store) {
	a, b := newTenant(t, s, "A"), newTenant(t, s, "B")
	srv := uuid()
	plugin, cloud := store.ProbeSourcePlugin, store.ProbeSourceCloud
	check(t, s.RecordProbeStats(ctx, a, srv, plugin, t0.Add(10*time.Second), hist(30_000, 40_000, 50_000), 50_000))
	check(t, s.RecordProbeStats(ctx, a, srv, plugin, t0.Add(50*time.Second), hist(200_000), 200_000))
	check(t, s.RecordProbeStats(ctx, a, srv, cloud, t0, hist(5_000), 5_000))
	check(t, s.RecordProbeStats(ctx, a, uuid(), plugin, t0.Add(time.Minute), hist(10_000, 10_000, 10_000, 10_000), 10_000))
	check(t, s.RecordProbeStats(ctx, b, srv, plugin, t0, hist(1_000, 1_000), 1_000))
	check(t, s.RecordProbeStats(ctx, a, srv, plugin, t0, store.ProbeHistogram{}, 0))
	rows, err := s.ListProbeStats(ctx, a, srv, plugin, t0)
	check(t, err)
	if len(rows) != 1 || rows[0].Histogram.Count() != 4 || rows[0].MaxUs != 200_000 || !rows[0].Minute.Equal(t0) || rows[0].Source != plugin {
		t.Fatalf("merged minute %+v", rows)
	}
	if all, _ := s.ListProbeStats(ctx, a, "", plugin, t0); len(all) != 2 {
		t.Fatal("all servers")
	}
	if c, _ := s.ListProbeStats(ctx, a, srv, cloud, t0); len(c) != 1 || c[0].Histogram.Count() != 1 {
		t.Fatal("sources must be stored separately")
	}
	sum, err := s.ProbeSummary(ctx, a, plugin, t0)
	check(t, err)
	if sum.Count != 8 || sum.MaxUs != 200_000 || sum.P50 < 10_000 || sum.P50 > 13_000 || sum.P99 != 200_000 {
		t.Fatalf("summary %+v", sum)
	}
	g, err := s.GlobalProbeSummary(ctx, plugin, t0)
	check(t, err)
	if g.Count != 10 || g.MaxUs != 200_000 {
		t.Fatalf("global %+v", g)
	}
	if empty, _ := s.ProbeSummary(ctx, a, plugin, t0.Add(time.Hour)); empty.Count != 0 || empty.P95 != 0 {
		t.Fatal("empty summary")
	}
	if n, _ := s.PurgeProbeStats(ctx, a, t0.Add(time.Minute)); n != 2 {
		t.Fatal("purge probe stats")
	}
}

func testAudit(t *testing.T, s store.Store) {
	a, b := newTenant(t, s, "A"), newTenant(t, s, "B")
	for i := 0; i < 5; i++ {
		check(t, s.InsertAudit(ctx, &store.AuditEntry{TenantID: a, Principal: "user:alice", Action: "tenant.update",
			Target: a, Detail: json.RawMessage(fmt.Sprintf(`{"i":%d}`, i)), CreatedAt: t0.Add(time.Duration(i) * time.Second)}))
	}
	check(t, s.InsertAudit(ctx, &store.AuditEntry{TenantID: b, Principal: "system", Action: "x", CreatedAt: t0}))
	wantErr(t, s.InsertAudit(ctx, &store.AuditEntry{TenantID: b, Principal: "system", Action: "x", Detail: json.RawMessage("nope")}), store.ErrInvalid)
	p1, next, err := s.ListAudit(ctx, a, store.Page{Limit: 3})
	check(t, err)
	p2, next2, err := s.ListAudit(ctx, a, store.Page{Limit: 3, Cursor: next})
	check(t, err)
	if len(p1) != 3 || len(p2) != 2 || next2 != "" || string(p1[0].Detail) == "" {
		t.Fatalf("audit pages %d %d", len(p1), len(p2))
	}
	var d map[string]int
	if err := json.Unmarshal(p1[0].Detail, &d); err != nil || d["i"] != 4 {
		t.Fatalf("newest first: %s", p1[0].Detail)
	}
	if n, _ := s.PurgeAudit(ctx, a, t0.Add(2*time.Second)); n != 2 {
		t.Fatal("purge audit")
	}
}

func testErasure(t *testing.T, s store.Store) {
	a, b := newTenant(t, s, "A"), newTenant(t, s, "B")
	player, bystander := uuid(), uuid()
	srv := uuid()
	check(t, s.UpsertPlayer(ctx, a, player, "Cheater", srv, t0))
	check(t, s.UpsertPlayer(ctx, b, player, "Cheater", srv, t0))
	own := &store.Clip{ID: uuid(), TenantID: a, ServerID: srv, PlayerUUID: player, Codec: 1, Data: []byte{1}, CreatedAt: t0}
	asTarget := &store.Clip{ID: uuid(), TenantID: a, ServerID: srv, PlayerUUID: bystander, Codec: 1, Data: []byte{1}, Subjects: []string{player}, CreatedAt: t0}
	unrelated := &store.Clip{ID: uuid(), TenantID: a, ServerID: srv, PlayerUUID: bystander, Codec: 1, Data: []byte{1}, CreatedAt: t0}
	for _, c := range []*store.Clip{own, asTarget, unrelated} {
		check(t, s.SaveClip(ctx, c))
	}
	active := verdict(a, srv, player, pb.Action_ACTION_BAN, t0)
	active.ClipIDs = []string{own.ID}
	old := verdict(a, srv, player, pb.Action_ACTION_BAN, t0)
	alert := verdict(a, srv, player, pb.Action_ACTION_ALERT, t0)
	for _, v := range []*store.Verdict{active, old, alert} {
		_, err := s.UpsertVerdict(ctx, v)
		check(t, err)
	}
	for _, v := range []*store.Verdict{active, old} {
		_, err := s.ApplyAck(ctx, store.Ack{TenantID: a, ServerID: srv, VerdictID: v.ID, Executed: true})
		check(t, err)
	}
	check(t, s.OverturnBan(ctx, a, old.ID, store.BanOverturn{By: "user:x"}))
	check(t, s.CreateAppeal(ctx, &store.Appeal{TenantID: a, VerdictID: active.ID, PlayerUUID: player, Message: "m", Contact: "c"}, store.DefaultAppealLimits))
	check(t, s.InsertLabel(ctx, &store.Label{TenantID: a, PlayerUUID: player, VerdictID: active.ID, Label: store.LabelCheat, Source: store.SourceConfirmed, WindowStart: t0, WindowEnd: t0}))
	check(t, s.AddReputationContrib(ctx, store.ReputationContrib{TenantID: a, PlayerUUID: player, VerdictID: active.ID, Weight: 1}))
	_, _, err := s.RecordModerationLabel(ctx, moderation(a, "1", store.ModerationBanAdded, player, t0))
	check(t, err)
	_, _, err = s.RecordModerationLabel(ctx, moderation(b, "1", store.ModerationBanAdded, player, t0))
	check(t, err)

	check(t, s.UpsertReviewSkip(ctx, store.ReviewSkip{TenantID: a, PlayerUUID: player, SkippedBy: "u", Until: t0.Add(time.Hour)}))
	check(t, s.UpsertReviewSkip(ctx, store.ReviewSkip{TenantID: b, PlayerUUID: player, SkippedBy: "u", Until: t0.Add(time.Hour)}))

	check(t, s.BeginErasure(ctx, a, player, t0))
	counts, err := s.EraseSubject(ctx, a, player)
	check(t, err)
	want := map[string]int64{"players": 1, "player_names": 1, "clips": 2, "verdicts": 2, "verdicts_minimised": 1, "bans": 1, "appeals": 1, "labels": 1, "reputation_contrib": 1,
		"moderation_labels": 1, "review_skips": 1}
	for k, n := range want {
		if counts[k] != n {
			t.Errorf("counts[%s] = %d, want %d (all: %v)", k, counts[k], n, counts)
		}
	}
	_, err = s.GetPlayer(ctx, a, player)
	wantErr(t, err, store.ErrNotFound)
	if _, err := s.GetPlayer(ctx, b, player); err != nil {
		t.Fatal("other tenant's player erased")
	}
	if _, err := s.GetClip(ctx, a, unrelated.ID); err != nil {
		t.Fatal("unrelated clip erased")
	}
	_, err = s.GetClip(ctx, a, asTarget.ID)
	wantErr(t, err, store.ErrNotFound)
	kept, err := s.GetVerdict(ctx, a, active.ID)
	check(t, err)
	if kept.PlayerName != "" || kept.Reason != "" || string(kept.Evidence) != "{}" || len(kept.ClipIDs) != 0 || kept.Payload != nil ||
		kept.Score != 130 || len(kept.Checks) != 2 || kept.PlayerUUID != player {
		t.Fatalf("minimal record %+v", kept)
	}
	if bn, err := s.GetBan(ctx, a, active.ID); err != nil || !bn.Active || bn.Reason != "" {
		t.Fatalf("active ban must stay (minimal): %+v %v", bn, err)
	}
	_, err = s.GetVerdict(ctx, a, old.ID)
	wantErr(t, err, store.ErrNotFound)

	check(t, s.CompleteErasure(ctx, a, player, counts, t0.Add(time.Minute)))
	e, err := s.GetErasure(ctx, a, player)
	check(t, err)
	if !e.CompletedAt.Equal(t0.Add(time.Minute)) || e.Counts["clips"] != 2 {
		t.Fatalf("erasure %+v", e)
	}
	check(t, s.BeginErasure(ctx, a, player, t0.Add(time.Hour)))
	e, _ = s.GetErasure(ctx, a, player)
	if !e.CompletedAt.IsZero() || !e.RequestedAt.Equal(t0.Add(time.Hour)) {
		t.Fatal("restart must reset completion")
	}
	list, err := s.ListErasures(ctx, a, t0)
	check(t, err)
	if len(list) != 1 {
		t.Fatalf("list %+v", list)
	}
	_, err = s.GetErasure(ctx, b, player)
	wantErr(t, err, store.ErrNotFound)
}

func testMeta(t *testing.T, s store.Store) {
	_, err := s.GetMeta(ctx, store.MetaLicensePepper)
	wantErr(t, err, store.ErrNotFound)
	v, err := s.PutMetaIfAbsent(ctx, store.MetaLicensePepper, []byte("first"))
	check(t, err)
	v2, err := s.PutMetaIfAbsent(ctx, store.MetaLicensePepper, []byte("second"))
	check(t, err)
	if string(v) != "first" || string(v2) != "first" {
		t.Fatalf("meta %q %q", v, v2)
	}
	got, err := s.GetMeta(ctx, store.MetaLicensePepper)
	if err != nil || string(got) != "first" {
		t.Fatal("get meta")
	}
}

func testRetention(t *testing.T, s store.Store) {
	a := newTenant(t, s, "A")
	player := uuid()
	day := 24 * time.Hour
	old := t0.Add(-800 * day)
	v := verdict(a, "s", player, pb.Action_ACTION_ALERT, old)
	_, _ = s.UpsertVerdict(ctx, v)
	check(t, s.InsertAudit(ctx, &store.AuditEntry{TenantID: a, Principal: "system", Action: "x", CreatedAt: old}))
	check(t, s.RecordPeakPlayers(ctx, a, old, 5))
	check(t, s.RecordProbeStats(ctx, a, "s", store.ProbeSourcePlugin, old, hist(1), 1))
	check(t, s.InsertLabel(ctx, &store.Label{TenantID: a, PlayerUUID: player, Label: store.LabelLegit, Source: store.SourceManual, WindowStart: old, WindowEnd: old, CreatedAt: old}))
	check(t, s.SaveClip(ctx, &store.Clip{ID: uuid(), TenantID: a, ServerID: "s", PlayerUUID: player, Codec: 1, Data: []byte{1}, CreatedAt: old}))
	check(t, s.UpsertPlayer(ctx, a, player, "OldName", "s", old))
	check(t, s.UpsertPlayer(ctx, a, uuid(), "Recent", "s", t0))
	check(t, s.AddReputationContrib(ctx, store.ReputationContrib{TenantID: a, PlayerUUID: player, VerdictID: "v", Weight: 1, CreatedAt: old}))
	check(t, s.BeginErasure(ctx, a, uuid(), t0.Add(-4*365*day)))
	check(t, s.BeginErasure(ctx, a, uuid(), t0.Add(-day)))
	for _, m := range []*store.ModerationLabel{moderation(a, "1", store.ModerationBanAdded, player, old), moderation(a, "2", store.ModerationBanAdded, player, t0)} {
		_, _, err := s.RecordModerationLabel(ctx, m)
		check(t, err)
	}

	// Bans outlive their verdicts: an active ban keeps its verdict, an overturned one is kept for a
	// year after the overturn, a timed one for a year after it ends.
	activeV := verdict(a, "s", player, pb.Action_ACTION_BAN, old)
	endedV := verdict(a, "s", player, pb.Action_ACTION_BAN, old)
	recentV := verdict(a, "s", player, pb.Action_ACTION_BAN, old)
	timedV := verdict(a, "s", player, pb.Action_ACTION_BAN, old)
	timedV.BanDurationS = 7 * 24 * 3600
	for _, x := range []*store.Verdict{activeV, endedV, recentV, timedV} {
		_, err := s.UpsertVerdict(ctx, x)
		check(t, err)
		_, err = s.ApplyAck(ctx, store.Ack{TenantID: a, ServerID: "s", VerdictID: x.ID, Executed: true, At: old})
		check(t, err)
	}
	check(t, s.OverturnBan(ctx, a, endedV.ID, store.BanOverturn{By: "user:x", At: t0.Add(-400 * day)}))
	check(t, s.OverturnBan(ctx, a, recentV.ID, store.BanOverturn{By: "user:x", At: t0.Add(-30 * day)}))
	tb, _ := s.GetBan(ctx, a, timedV.ID)
	if !tb.EndsAt.Equal(old.Add(7*day)) || !tb.Ongoing(old.Add(day)) || tb.Ongoing(t0) {
		t.Fatalf("timed ban end %v", tb.EndsAt)
	}
	yes, no := true, false
	if list, _, _ := s.ListBans(ctx, a, store.BanFilter{Active: &yes, At: t0}, store.Page{}); len(list) != 1 || list[0].VerdictID != activeV.ID {
		t.Fatalf("ongoing bans %+v", list)
	}
	if list, _, _ := s.ListBans(ctx, a, store.BanFilter{Active: &no, At: t0}, store.Page{}); len(list) != 3 {
		t.Fatalf("ended bans %d", len(list))
	}

	counts, err := store.Purge(ctx, s, a, t0, store.DefaultRetention)
	check(t, err)
	want := map[string]int64{"clips": 1, "verdicts": 4, "bans": 2, "labels": 1, "usage_daily": 1, "probe_stats": 1, "audit_log": 1,
		"players": 1, "player_names": 1, "reputation_contrib": 1, "erasures": 1, "moderation_labels": 1}
	for table, n := range want {
		if counts[table] != n {
			t.Errorf("%s purged %d, want %d", table, counts[table], n)
		}
	}
	if _, err := s.GetVerdict(ctx, a, activeV.ID); err != nil {
		t.Error("verdict of an active ban purged")
	}
	if _, err := s.GetBan(ctx, a, recentV.ID); err != nil {
		t.Error("recently overturned ban purged with its verdict")
	}
	for _, id := range []string{endedV.ID, timedV.ID} {
		if _, err := s.GetBan(ctx, a, id); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("ban ended over a year ago kept: %v", err)
		}
	}
	if _, err := s.GetPlayer(ctx, a, player); !errors.Is(err, store.ErrNotFound) {
		t.Error("player unseen for 2 years kept")
	}
}

func testConcurrentWrites(t *testing.T, s store.Store) {
	a := newTenant(t, s, "A")
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			p := uuid()
			if err := s.UpsertPlayer(ctx, a, p, fmt.Sprintf("p%d", i), "s", t0); err != nil {
				errs <- err
				return
			}
			if _, err := s.GetPlayer(ctx, a, p); err != nil {
				errs <- err
			}
			if err := s.RecordPeakPlayers(ctx, a, t0, i); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if days, _ := s.ListUsage(ctx, a, t0); len(days) != 1 || days[0].PeakPlayers != 31 {
		t.Fatalf("max-upsert under concurrency: %+v", days)
	}
}

func testReview(t *testing.T, s store.Store) {
	a, b := newTenant(t, s, "A"), newTenant(t, s, "B")
	srv := uuid()
	now := t0.Add(40 * 24 * time.Hour)
	add := func(tenant, player string, action pb.Action, age time.Duration) *store.Verdict {
		v := verdict(tenant, srv, player, action, now.Add(-age))
		_, err := s.UpsertVerdict(ctx, v)
		check(t, err)
		return v
	}
	ids := func(vs []store.Verdict) map[string]bool {
		out := map[string]bool{}
		for _, v := range vs {
			out[v.ID] = true
		}
		return out
	}
	plain, skipped, decided, staleDecision := uuid(), uuid(), uuid(), uuid()
	open := add(a, plain, pb.Action_ACTION_ALERT, time.Hour)
	newer := add(a, plain, pb.Action_ACTION_KICK, time.Minute)
	oldV := add(a, plain, pb.Action_ACTION_ALERT, 7*24*time.Hour+time.Minute)
	unban := add(a, plain, pb.Action_ACTION_UNBAN, time.Minute)
	unmitigate := add(a, plain, pb.Action_ACTION_UNMITIGATE, time.Minute)
	skippedV := add(a, skipped, pb.Action_ACTION_ALERT, time.Hour)
	decidedOpen := add(a, decided, pb.Action_ACTION_ALERT, time.Hour)
	decidedV := add(a, decided, pb.Action_ACTION_ALERT, 2*time.Hour)
	check(t, s.DecideVerdict(ctx, a, decidedV.ID, store.StatusConfirmed, store.DecidedByStaff))
	staleOpen := add(a, staleDecision, pb.Action_ACTION_ALERT, time.Hour)
	staleDecided := add(a, staleDecision, pb.Action_ACTION_ALERT, 31*24*time.Hour)
	other := add(b, plain, pb.Action_ACTION_ALERT, time.Hour)
	expiredV := add(a, uuid(), pb.Action_ACTION_ALERT, time.Hour)
	check(t, s.SetVerdictStatus(ctx, a, expiredV.ID, store.StatusExpired))
	check(t, s.DecideVerdict(ctx, a, staleDecided.ID, store.StatusConfirmed, store.DecidedByStaff))

	check(t, s.UpsertReviewSkip(ctx, store.ReviewSkip{TenantID: a, PlayerUUID: skipped, SkippedBy: "u", Until: now.Add(time.Hour), CreatedAt: now}))
	got, err := s.ReviewCandidates(ctx, a, now)
	check(t, err)
	in := ids(got)
	for name, v := range map[string]*store.Verdict{"open": open, "newer": newer, "player with an old staff decision": staleOpen} {
		if !in[v.ID] {
			t.Errorf("%s missing from candidates", name)
		}
	}
	for name, v := range map[string]*store.Verdict{"older than 7 days": oldV, "unban": unban, "unmitigate": unmitigate, "skipped player": skippedV,
		"staff-decided player": decidedOpen, "decided verdict": decidedV, "expired": expiredV, "other tenant": other} {
		if in[v.ID] {
			t.Errorf("%s is a candidate", name)
		}
	}
	if len(got) < 2 || got[0].ID != newer.ID {
		t.Errorf("candidates not newest first: %d", len(got))
	}

	// A skip is replaced by the player's next one and ends at its until.
	check(t, s.UpsertReviewSkip(ctx, store.ReviewSkip{TenantID: a, PlayerUUID: skipped, SkippedBy: "v", Note: "n", Until: now.Add(-time.Second), CreatedAt: now}))
	got, err = s.ReviewCandidates(ctx, a, now)
	check(t, err)
	if !ids(got)[skippedV.ID] {
		t.Error("player whose skip ended is not a candidate")
	}

	counts, err := s.CountPlayerVerdicts(ctx, a, []string{plain, uuid()}, now)
	check(t, err)
	if len(counts) != 1 || counts[plain] != 4 {
		t.Errorf("counts %v, want 4 for the player (old verdict excluded, corrective included)", counts)
	}
	counts, err = s.CountPlayerVerdicts(ctx, a, nil, now)
	check(t, err)
	if len(counts) != 0 {
		t.Errorf("counts of no players: %v", counts)
	}
}
