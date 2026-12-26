package main

import (
	"strings"
	"testing"
	"time"
)

type fakePR struct {
	status, verify   *Status
	files            []string
	filesErr         bool
	base             string
	behind           int
	passed           string
	verdictAt        string
	fixed            *Fixed
	blocks           map[string]string
	ticket           string
	rounds           int
	roundsErr        bool
	builder          string
	stuck            string
	ownerOK          bool
	mergeable        string
	held             bool
	wait, fix, tries *Stamped
	spec             string
}

func (f fakePR) Status() (Status, bool) {
	if f.status == nil {
		return Status{}, false
	}
	return *f.status, true
}
func (f fakePR) VerifyStatus() (Status, bool) {
	if f.verify == nil {
		return Status{}, false
	}
	return *f.verify, true
}
func (f fakePR) Files() ([]string, bool)     { return f.files, !f.filesErr }
func (f fakePR) MergeBase() (string, bool)   { return f.base, f.base != "" }
func (f fakePR) Behind() (int, bool)         { return f.behind, true }
func (f fakePR) PassedBefore() string        { return f.passed }
func (f fakePR) LastVerdict() (string, bool) { return f.verdictAt, true }
func (f fakePR) Fixed() (Fixed, bool) {
	if f.fixed == nil {
		return Fixed{}, false
	}
	return *f.fixed, true
}
func (f fakePR) FactoryBlock(file, ref string) string { return f.blocks[file+"@"+ref] }
func (f fakePR) Ticket() (string, bool)               { return f.ticket, f.ticket != "" }
func (f fakePR) FailRounds() (int, bool)              { return f.rounds, !f.roundsErr }
func (f fakePR) Builder(string) (string, bool)        { return f.builder, f.builder != "" }
func (f fakePR) StuckSince(time.Time) (string, bool)  { return f.stuck, true }
func (f fakePR) OwnerApproved() bool                  { return f.ownerOK }
func (f fakePR) Mergeable() string                    { return f.mergeable }
func (f fakePR) Held() bool                           { return f.held }
func (f fakePR) Wait() (Stamped, bool)                { return deref(f.wait) }
func (f fakePR) Fix() (Stamped, bool)                 { return deref(f.fix) }
func (f fakePR) UpdateTries() (Stamped, bool)         { return deref(f.tries) }
func (f fakePR) SpecVerified() (string, bool)         { return f.spec, f.spec != "" }

func deref(s *Stamped) (Stamped, bool) {
	if s == nil {
		return Stamped{}, false
	}
	return *s, true
}

var (
	now = time.Unix(2000000000, 0)
	cfg = Config{Name: "lab", Dir: "/d", Repo: "own/lab", Integration: "dev", Default: "main", MaxRounds: 3,
		ErrorRetry: 600 * time.Second, StalePending: time.Hour, BuilderTimeout: time.Hour}
	sha  = "abcdef0123456789"
	feat = PR{N: 7, SHA: sha, Base: "dev", Head: "gemini/tes-1", Body: "Ticket: TES-1"}
)

func st(state, desc string, ago time.Duration) *Status { return &Status{state, now.Add(-ago), desc} }

func ready() fakePR {
	return fakePR{status: &Status{State: "none"}, files: []string{"a.go"}, base: "base1", ticket: "TES-1", builder: "gemini"}
}

func with(f fakePR, mod func(*fakePR)) fakePR { mod(&f); return f }

func check(t *testing.T, name string, got []Action, want ...string) {
	t.Helper()
	var g []string
	for _, a := range got {
		g = append(g, a.Key())
	}
	if strings.Join(g, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\n got: %s\nwant: %s", name, strings.Join(g, "\n      "), strings.Join(want, "\n      "))
	}
}

func TestFeature(t *testing.T) {
	review := "review #7 round 1 abcdef0 ticket TES-1"
	rmTries := "rm /d/factory-lab.update-7"
	for _, tc := range []struct {
		name string
		pr   PR
		f    fakePR
		want []string
	}{
		{"status read fails", feat, fakePR{}, nil},
		{"no status reviews", feat, ready(), []string{rmTries, review}},
		{"success lands", feat, with(ready(), func(f *fakePR) { f.status = st("success", "PASS", 0) }), []string{"land #7"}},
		{"fail spent parks", feat, with(ready(), func(f *fakePR) { f.status = st("failure", "FAIL", 0); f.rounds = 3 }), []string{
			"label #7 +parked",
			"comment #7 **Codex review** stopped after 3 failed rounds. Labelled parked. Stop working on this PR and report to the coordinator, who resolves it and removes the label.",
			"log #7 parked after 3"}},
		{"fail fresh waits", feat, with(ready(), func(f *fakePR) { f.status = st("failure", "FAIL", 10*time.Minute); f.rounds = 1 }), nil},
		{"pending fresh waits", feat, with(ready(), func(f *fakePR) { f.status = st("pending", "Codex is reviewing", 59*time.Minute) }), nil},
		{"pending stale reviews", feat, with(ready(), func(f *fakePR) { f.status = st("pending", "Codex is reviewing", 61*time.Minute) }), []string{
			"log #7 stale pending", rmTries, review}},
		{"error waits", feat, with(ready(), func(f *fakePR) { f.status = st("error", "No verdict on the last line", 600*time.Second) }), nil},
		{"error retries", feat, with(ready(), func(f *fakePR) { f.status = st("error", "No verdict on the last line", 601*time.Second); f.rounds = 1 }), []string{
			"log #7 retry after error", rmTries, "review #7 round 2 abcdef0 ticket TES-1"}},
		{"rereview status retries at once", feat, with(ready(), func(f *fakePR) { f.status = st("error", "Re-review requested", 0) }), []string{
			"log #7 retry after error", rmTries, review}},
		{"no ticket stays quiet", feat, with(ready(), func(f *fakePR) { f.status = st("error", "No linked ticket", time.Hour); f.ticket = "" }), nil},
		{"ticket added reviews", feat, with(ready(), func(f *fakePR) { f.status = st("error", "No linked ticket", 0) }), []string{
			"log #7 retry after error", rmTries, review}},
		{"no ticket", feat, with(ready(), func(f *fakePR) { f.ticket = "" }), []string{
			"status abcdef0 error No linked ticket",
			"comment #7 **Codex review** skipped: no linked ticket. Add `Ticket: <issue>` to the PR body.",
			"log #7 no ticket"}},
		{"protected", feat, with(ready(), func(f *fakePR) { f.files = []string{"x", ".agents/skills/a/SKILL.md"} }), []string{
			"status abcdef0 failure Touches protected paths",
			"comment #7 **Codex review** skipped: this PR touches skills. Only the owner changes those, through setup.sh.",
			"log #7 protected paths"}},
		{"files fail", feat, with(ready(), func(f *fakePR) { f.filesErr = true }), nil},
		{"factory block changed", feat, with(ready(), func(f *fakePR) {
			f.files = []string{"AGENTS.md"}
			f.blocks = map[string]string{"AGENTS.md@base1": "a", "AGENTS.md@" + sha: "b"}
		}), []string{
			"status abcdef0 failure Changes the factory block",
			"comment #7 **Codex review** skipped: this PR changes the factory block in AGENTS.md. Only setup.sh changes the factory block.",
			"log #7 factory block changed"}},
		{"factory block same", feat, with(ready(), func(f *fakePR) { f.files = []string{"AGENTS.md", "docs/CLAUDE.md"} }), []string{rmTries, review}},
		{"behind updates", feat, with(ready(), func(f *fakePR) { f.behind = 2 }), []string{
			"update-branch #7 abcdef0 ? [rm /d/factory-lab.update-7; log #7 updated from dev (was 2 behind)] : [update-failed #7 ]"}},
		{"up to date but spent parks", feat, with(ready(), func(f *fakePR) { f.rounds = 3 }), []string{
			rmTries, "label #7 +parked",
			"comment #7 **Codex review** stopped after 3 failed rounds. Labelled parked. Stop working on this PR and report to the coordinator, who resolves it and removes the label.",
			"log #7 parked after 3"}},
		{"rounds fail", feat, with(ready(), func(f *fakePR) { f.roundsErr = true }), []string{rmTries}},
		{"rereview label", PR{N: 7, SHA: sha, Base: "dev", Head: "x", Labels: []string{"rereview"}}, with(ready(), func(f *fakePR) { f.status = st("success", "PASS", 0) }), []string{
			"label #7 -rereview ? [rm /d/runs/lab-pr7.cut; status abcdef0 error Re-review requested; log #7 re-review requested; log #7 retry after error; rm /d/factory-lab.update-7; review #7 round 1 abcdef0 ticket TES-1] : []"}},
		{"other base", PR{N: 7, Base: "feature"}, ready(), nil},
	} {
		check(t, tc.name, decidePR(cfg, now, tc.pr, tc.f), tc.want...)
	}
}

func TestStalledFix(t *testing.T) {
	failed := func(f *fakePR) { f.status = st("failure", "FAIL", 61*time.Minute); f.rounds = 1 }
	redispatch := "redispatch #7 The previous fix run did not push within the time limit. If the branch conflicts with dev, merge origin/dev and resolve it. Fix each finding in the latest Codex review. Avoid commands that wait on stdin; give long checks a timeout."
	for _, tc := range []struct {
		name string
		pr   PR
		f    fakePR
		want []string
	}{
		{"not a builder branch", PR{N: 7, SHA: sha, Base: "dev", Head: "fix/x"}, with(ready(), failed), nil},
		{"gemini held", feat, with(ready(), func(f *fakePR) { failed(f); f.held = true }), nil},
		{"no builder label", feat, with(ready(), func(f *fakePR) { failed(f); f.builder = "" }), nil},
		{"stuck parks", feat, with(ready(), func(f *fakePR) { failed(f); f.stuck = "https://x/1" }), []string{
			"label #7 +parked",
			"comment #7 **Codex review** stopped: the gemini builder says only a human can unblock it (https://x/1). Labelled parked for the coordinator.",
			"log #7 parked: gemini builder stuck", "rm /d/runs/lab-pr7.wait"}},
		{"too soon", feat, with(ready(), func(f *fakePR) { failed(f); f.status = st("failure", "FAIL", time.Hour) }), nil},
		{"first timeout redispatches", feat, with(ready(), failed), []string{
			"stamp /d/runs/lab-pr7.wait abcdef0", "log #7 gemini fix run did not push in time, re-dispatching", redispatch}},
		{"second wait", feat, with(ready(), func(f *fakePR) { failed(f); f.wait = &Stamped{SHA: sha, At: now.Unix() - 3600} }), nil},
		{"second timeout parks", feat, with(ready(), func(f *fakePR) { failed(f); f.wait = &Stamped{SHA: sha, At: now.Unix() - 3601} }), []string{
			"label #7 +parked",
			"comment #7 **Codex review** stopped: the gemini fix run did not push within 60 minutes, twice. Labelled parked for the coordinator.",
			"log #7 parked: gemini fix run never pushed", "rm /d/runs/lab-pr7.wait"}},
		{"conflict status", feat, with(ready(), func(f *fakePR) { f.status = st("error", "Merge conflict", 61*time.Minute) }), []string{
			"stamp /d/runs/lab-pr7.wait abcdef0", "log #7 gemini fix run did not push in time, re-dispatching", redispatch}},
		{"protected failure goes through stalled fix", feat, with(ready(), func(f *fakePR) { f.status = st("failure", "Touches protected paths", 61*time.Minute); f.rounds = 9 }), nil},
	} {
		check(t, tc.name, decidePR(cfg, now, tc.pr, tc.f), tc.want...)
	}
}

func TestRedispatch(t *testing.T) {
	prompt := func(t, v, task string) string { return task }
	check(t, "held", decideRedispatch(cfg, now, feat, "x", with(ready(), func(f *fakePR) { f.held = true }), prompt),
		"log #7 gemini fix waits for the daily cloud time reset")
	check(t, "in flight", decideRedispatch(cfg, now, feat, "x", with(ready(), func(f *fakePR) { f.fix = &Stamped{SHA: sha, At: now.Unix() - 3599} }), prompt),
		"log #7 gemini fix run already started on abcdef0; not starting another")
	check(t, "stale fix", decideRedispatch(cfg, now, feat, "x", with(ready(), func(f *fakePR) { f.fix = &Stamped{SHA: sha, At: now.Unix() - 3600} }), prompt),
		"dispatch gemini TES-1 #7 fix ? [stamp /d/runs/lab-pr7.fix abcdef0] : []")
	got := decideRedispatch(cfg, now, feat, "Do it.", ready(), prompt)
	if p := got[0].(Try).Do.(Dispatch).Prompt; p != "Task: PR #7 on branch gemini/tes-1. Do it. Push to gemini/tes-1; do not open a new PR." {
		t.Errorf("task %q", p)
	}
	check(t, "no ticket", decideRedispatch(cfg, now, feat, "x", fakePR{}, prompt))
}

func TestUpdateFailed(t *testing.T) {
	conflictKeys := []string{"rm /d/factory-lab.update-7", "status abcdef0 error Merge conflict",
		"comment #7 **Codex review** waiting: this branch conflicts with `dev`. Merge `dev` into it, resolve the conflicts, and push.",
		"log #7 merge conflict with dev",
		"redispatch #7 It conflicts with dev. Merge origin/dev into it, resolve the conflicts, and re-run the checks."}
	check(t, "conflict text", decideUpdateFailed(cfg, feat, "gh: merge conflict between base and head (HTTP 422)", fakePR{}), conflictKeys...)
	check(t, "unmergeable", decideUpdateFailed(cfg, feat, "x", fakePR{mergeable: "false"}), conflictKeys...)
	check(t, "first", decideUpdateFailed(cfg, feat, "gh: boom\nmore (HTTP 422)", fakePR{tries: &Stamped{SHA: "other", N: 5}}),
		"write /d/factory-lab.update-7 "+sha+" 1\n", "log #7 update from dev failed (1): gh: boom more (HTTP 422)")
	check(t, "third", decideUpdateFailed(cfg, feat, "e", fakePR{tries: &Stamped{SHA: sha, N: 2}}),
		"write /d/factory-lab.update-7 "+sha+" 3\n", "log #7 update from dev failed (3): e", "status abcdef0 error Cannot update from dev; see the gate log")
}

func TestLand(t *testing.T) {
	merge := "merge #7 squash abcdef0 ? [log #7 merged (squash) abcdef0; touch /d/archive-due; delete-head #7] : [log #7 merge failed abcdef0; conflict-if-unmergeable #7]"
	check(t, "plain", decideLand(cfg, Land{PR: feat}, fakePR{files: []string{"a"}}), merge)
	check(t, "workflow no ask", decideLand(cfg, Land{PR: feat}, fakePR{files: []string{".github/workflows/ci.yml"}}))
	check(t, "workflow ask", decideLand(cfg, Land{PR: feat, Ask: true}, fakePR{files: []string{".github/workflows/ci.yml"}}),
		"ensure-label owner-approve", "label #7 +owner-approve",
		"comment #7 **Codex review** passed. Workflow changes need the owner's approval: @own, approve this PR to merge it.",
		"log #7 awaiting owner approval")
	check(t, "workflow approved", decideLand(cfg, Land{PR: feat}, fakePR{files: []string{".github/workflows/ci.yml"}, ownerOK: true}), merge)
	two := cfg
	two.ReviewsAtOnce = 2
	check(t, "two at once, up to date", decideLand(two, Land{PR: feat, Ask: true}, fakePR{files: []string{"a"}}), merge)
	check(t, "two at once, dev moved", decideLand(two, Land{PR: feat, Ask: true}, fakePR{files: []string{"a"}, behind: 1}),
		"update-branch #7 abcdef0 ? [rm /d/factory-lab.update-7; log #7 updated from dev (was 1 behind); stamp /d/runs/lab-pr7.bumped abcdef0] : [update-failed #7 ]")
	check(t, "files fail", decideLand(cfg, Land{PR: feat}, fakePR{filesErr: true}), merge)
}

func TestPromotion(t *testing.T) {
	promo := PR{N: 9, SHA: sha, Base: "main", Head: "dev"}
	merge := "merge #9 merge abcdef0 ? [log #9 merged (merge) abcdef0; touch /d/archive-due; sync-integration] : [log #9 merge failed abcdef0]"
	check(t, "not from dev", decidePR(cfg, now, PR{N: 9, Base: "main", Head: "x"}, fakePR{}))
	check(t, "unverified", decidePR(cfg, now, promo, fakePR{}))
	check(t, "verify status", decidePR(cfg, now, promo, fakePR{verify: st("success", "", 0)}),
		"status abcdef0 success Verified feature; promoting", merge)
	check(t, "spec comment", decidePR(cfg, now, promo, fakePR{spec: "TES-2", status: st("success", "PASS", 0)}),
		"log #9 verified via spec TES-2 comment", merge)
}

func TestSpecVerified(t *testing.T) {
	for h, want := range map[string]bool{
		"Verify: PASS on abcdef0":    true,
		"## Verify: PASS abcdef0":    true,
		"**Verify: PASS** (abcdef0)": true,
		"Verify: PASS on 1abcdef0":   false,
		"Note: Verify: PASS abcdef0": false,
		"Verify: FAIL abcdef0":       false,
		"Verify: PASS fedcba9":       false,
	} {
		if specVerified(sha, []string{h}) != want {
			t.Errorf("%q: want %v", h, want)
		}
	}
}

func TestFactoryBlock(t *testing.T) {
	text := "x\n<!-- factory:start -->\na\n<!-- factory:end -->\ny\n<!-- factory:start --> b\nc\n"
	if got := factoryBlock(text); got != "<!-- factory:start -->\na\n<!-- factory:end -->\n<!-- factory:start --> b\nc" {
		t.Errorf("got %q", got)
	}
}
