package main

import (
	"strings"
	"testing"
	"time"
)

func TestPickup(t *testing.T) {
	g := Candidate{"TES-1", "gemini", []string{"TES-0"}}
	ok := PickupFacts{BlockersDone: map[string]bool{"TES-0": true}, Started: "s1", Current: "r1", Prompt: "P"}
	started := "linear-move TES-1 s1 ? [dispatch gemini TES-1 build ? [record-build /d/runs/lab-build-TES-1; rm /d/runs/lab-build-TES-1.retry; linear-comment TES-1 The gate started a gemini build, run {run}. ? [] : [log TES-1: comment failed]] : [build-failed TES-1 gemini]] : [log TES-1: cannot move to started]"
	check(t, "starts", decidePickup(cfg, g, ok), started)
	check(t, "blocked", decidePickup(cfg, g, with2(ok, func(f *PickupFacts) { f.BlockersDone = nil })))
	check(t, "held", decidePickup(cfg, g, with2(ok, func(f *PickupFacts) { f.Held = true })))
	check(t, "codex ignores hold", decidePickup(cfg, Candidate{"TES-1", "codex", nil}, with2(ok, func(f *PickupFacts) { f.Held = true; f.Prompt = "P" })),
		"linear-move TES-1 s1 ? [dispatch codex TES-1 build ? [record-build /d/runs/lab-build-TES-1; rm /d/runs/lab-build-TES-1.retry; linear-comment TES-1 The gate started a codex build, run {run}. ? [] : [log TES-1: comment failed]] : [build-failed TES-1 codex]] : [log TES-1: cannot move to started]")
	check(t, "no started state", decidePickup(cfg, g, with2(ok, func(f *PickupFacts) { f.Started = "" })), "log TES-1: cannot move to started")
	if got := pickupTask(cfg, g); got != "Task: build this ticket. Branch gemini/tes-1 from origin/dev, push it, and open one PR into dev." {
		t.Error(got)
	}
}

func with2(f PickupFacts, mod func(*PickupFacts)) PickupFacts { mod(&f); return f }

func TestBuildFailed(t *testing.T) {
	check(t, "held", decideBuildFailed(BuildFailed{"TES-1", "gemini", "r1"}, true, "x"),
		"linear-move TES-1 r1 ? [] : [log TES-1: cannot move back to ready]",
		"linear-comment TES-1 Gemini's daily cloud machine time is used up. This stays in the queue; the gate starts it after the reset at midnight Pacific. ? [] : [log TES-1: comment failed]")
	check(t, "too many running", decideBuildFailed(BuildFailed{"TES-1", "gemini", "r1"}, true, "Antigravity refused the run: resource_exhausted: Reached the limit of 15 running environments; wait for one to stop or delete a conversation."),
		"linear-move TES-1 r1 ? [] : [log TES-1: cannot move back to ready]")
	check(t, "error", decideBuildFailed(BuildFailed{"TES-1", "codex", "r1"}, true, "Antigravity refused the run: nope"),
		"linear-comment TES-1 The gate could not start a codex build: Antigravity refused the run: nope Move this back to the ready state to retry. ? [] : [log TES-1: comment failed]")
}

type fakeBuild struct {
	retry        *BuildRecord
	builder      string
	pushed, held bool
	stuck        bool
	moved        bool
	saved        map[string]string
}

func (f fakeBuild) Retry() (BuildRecord, bool) {
	if f.retry == nil {
		return BuildRecord{}, false
	}
	return *f.retry, true
}
func (f fakeBuild) Builder() (string, bool)      { return f.builder, f.builder != "" }
func (f fakeBuild) BranchPushed() bool           { return f.pushed }
func (f fakeBuild) Held() bool                   { return f.held }
func (f fakeBuild) LocalStuck() bool             { return f.stuck }
func (f fakeBuild) Unfinished(run string) string { return f.saved[run] }
func (f fakeBuild) Started() bool                { return !f.moved }
func (f fakeBuild) Prompt(v string) string       { return "P " + v }

func TestBuildWatch(t *testing.T) {
	b := BuildRecord{"TES-1", now.Unix() - 3601, "run9"}
	g := fakeBuild{builder: "gemini"}
	clear := "rm /d/runs/lab-build-TES-1; rm /d/runs/lab-build-TES-1.retry"
	note := func(run string) string {
		return "linear-comment TES-1 The gate build run " + run + " opened no PR within 60 minutes. It may have stopped with STUCK; check the run in Antigravity. Move this back to the ready state to retry. ? [log TES-1 build: no PR after 60m, ticket told; " + clear + "; outcome build bad=true TES-1 run " + run + "] : []"
	}
	rerun := "dispatch gemini TES-1 build ? [record-build /d/runs/lab-build-TES-1.retry; log TES-1 build: no PR after 60m, started again; linear-comment TES-1 The gate build run run9 opened no PR within 60 minutes, so the gate started it once more, run {run}. ? [] : [log TES-1: comment failed]] : [" + note("run9") + "]"
	check(t, "young", decideBuildWatch(cfg, now, BuildRecord{"TES-1", now.Unix() - 3600, "r"}, nil, g))
	check(t, "pr found", decideBuildWatch(cfg, now, b, []string{"x", "Gemini/TES-1"}, g), "rm /d/runs/lab-build-TES-1", "rm /d/runs/lab-build-TES-1.retry", "outcome build bad=false ")
	check(t, "prefix only reruns", decideBuildWatch(cfg, now, b, []string{"gemini/tes-10"}, g), rerun)
	check(t, "ticket moved on", decideBuildWatch(cfg, now, b, nil, fakeBuild{builder: "gemini", moved: true}), note("run9"))
	check(t, "branch pushed", decideBuildWatch(cfg, now, b, nil, fakeBuild{builder: "gemini", pushed: true}), note("run9"))
	check(t, "held", decideBuildWatch(cfg, now, b, nil, fakeBuild{builder: "gemini", held: true}), note("run9"))
	if k := decideBuildWatch(cfg, now, b, nil, fakeBuild{builder: "codex", held: true})[0].(Try).Do.Key(); k != "dispatch codex TES-1 build" {
		t.Errorf("codex ignores hold: %s", k)
	}
	check(t, "local stuck", decideBuildWatch(cfg, now, b, nil, fakeBuild{builder: "gemini", stuck: true}), note("run9"))
	check(t, "no builder", decideBuildWatch(cfg, now, b, nil, fakeBuild{}), note("run9"))
	check(t, "retry running", decideBuildWatch(cfg, now, b, nil, fakeBuild{builder: "gemini", retry: &BuildRecord{At: now.Unix() - 3600, Run: "run10"}}))
	check(t, "retry failed too", decideBuildWatch(cfg, now, b, nil, fakeBuild{builder: "gemini", retry: &BuildRecord{At: now.Unix() - 3601, Run: "run10"}}), note("run10"))
	local := BuildRecord{"TES-1", now.Unix() - 3720, "local-1"}
	saved := map[string]string{"local-1": "unfinished/x"}
	check(t, "local run still saving", decideBuildWatch(cfg, now, local, nil, fakeBuild{builder: "gemini", held: true}))
	local.At--
	withBranch := strings.Replace(note("local-1"), "to retry. ?", "to retry. Its unfinished work is on branch unfinished/x. ?", 1)
	check(t, "unfinished work named", decideBuildWatch(cfg, now, local, nil, fakeBuild{builder: "gemini", held: true, saved: saved}), withBranch)
	check(t, "local run saved nothing", decideBuildWatch(cfg, now, local, nil, fakeBuild{builder: "gemini", held: true}), note("local-1"))
}

func TestArchive(t *testing.T) {
	start := "start-archive ? [rm /d/archive-due; touch /d/archive-last] : []"
	check(t, "stopped", decideArchive(cfg, ArchiveFacts{Stopped: true, Due: true}))
	check(t, "due", decideArchive(cfg, ArchiveFacts{Due: true, HasLast: true}), start)
	check(t, "recent", decideArchive(cfg, ArchiveFacts{HasLast: true, LastAge: 59 * time.Minute}))
	check(t, "hourly", decideArchive(cfg, ArchiveFacts{HasLast: true, LastAge: 59*time.Minute + time.Second}), start)
	check(t, "never", decideArchive(cfg, ArchiveFacts{}), start)
}

func TestGeminiWaiting(t *testing.T) {
	c := cfg
	c.Tracker, c.GeminiWatch, c.GeminiWatchEvery = "linear", true, 600*time.Second
	check(t, "due", decideGeminiWaiting(c, now, now.Unix()-600), "write /d/gemini-waiting-lab.last 2000000000\n", "gemini-waiting")
	check(t, "soon", decideGeminiWaiting(c, now, now.Unix()-599))
	check(t, "off", decideGeminiWaiting(cfg, now, 0))
}

func TestUpkeep(t *testing.T) {
	c := cfg
	c.LinearTeam = "TES"
	up := Issue{N: 5, Title: "upkeep", URL: "https://gh/5", NodeID: "N5"}
	issues := []Issue{up, {N: 6, Title: "flaky test", URL: "https://gh/6", Body: "b\n", Labels: []string{"health"}}, {N: 7, Title: "upkeep"}, {N: 8, Title: "other"}}
	u, health := splitUpkeep(issues)
	if u.N != 5 || len(health) != 1 || health[0].N != 6 {
		t.Fatalf("split %v %v", u, health)
	}
	team := &LinearTeam{"T", "L", "U"}
	check(t, "quiet", decideUpkeep(c, UpkeepFacts{Up: u}))
	check(t, "no team", decideUpkeep(c, UpkeepFacts{Up: u, Health: health}), "log upkeep: no Linear team TES")
	check(t, "already moved", decideUpkeep(c, UpkeepFacts{Up: u, Health: health, Team: team, Moved: map[int]bool{6: true}}),
		"close #6 ? [] : [log upkeep: #6 close failed]")
	check(t, "move", decideUpkeep(c, UpkeepFacts{Up: u, Health: health, Team: team}),
		`linear-create T "flaky test" label=L "b\n\nFrom GitHub: https://gh/6" ? [comment #6 Moved to Linear: [{id}]({url}) ? [] : [log upkeep: #6 link comment failed]; close #6 ? [log upkeep: #6 moved to {id}] : [log upkeep: #6 moved to {id} but close failed]] : [log upkeep: #6 Linear create failed]`)
	newc := []IssueComment{{11, "https://gh/c11", "report\n"}, {12, "https://gh/c12", "r2"}}
	check(t, "copy and rotate", decideUpkeep(c, UpkeepFacts{Up: u, New: newc, Team: team}),
		"linear-comment U report\n\nFrom GitHub: https://gh/c11 ? [write /d/upkeep-lab.last 11\n; log upkeep: comment 11 copied] : [log upkeep: comment 11 Linear copy failed; stop]",
		"linear-comment U r2\n\nFrom GitHub: https://gh/c12 ? [write /d/upkeep-lab.last 12\n; log upkeep: comment 12 copied] : [log upkeep: comment 12 Linear copy failed; stop]",
		"open-upkeep Upkeep report for the next run goes here as one comment. Previous run: https://gh/5 ? [pin-swap N5 {node} ? [] : [log upkeep: pin swap failed]; close #5 ? [] : [log upkeep: #5 close failed]; log upkeep: #5 closed, fresh issue opened] : [log upkeep: new issue failed]")
	check(t, "no linear upkeep issue", decideUpkeep(c, UpkeepFacts{Up: u, New: newc, Team: &LinearTeam{"T", "", ""}}), "log upkeep: no Linear issue titled upkeep")
}

func TestReportCheck(t *testing.T) {
	c := cfg
	c.UpkeepReportWait = 4 * time.Hour
	started := "1999985599"
	team := &LinearTeam{"T", "L", "U"}
	check(t, "too soon", decideReportCheck(c, now, ReportFacts{Started: "1999985600", Team: team}))
	check(t, "checked", decideReportCheck(c, now, ReportFacts{Started: started, Checked: started}))
	check(t, "reported", decideReportCheck(c, now, ReportFacts{Started: started, Team: team, Comments: 1}), "write /d/upkeep/lab.checked "+started+"\n")
	check(t, "query fails", decideReportCheck(c, now, ReportFacts{Started: started, QueryFailed: true}), "log upkeep: report check failed")
	check(t, "missing", decideReportCheck(c, now, ReportFacts{Started: started, Team: team}),
		`linear-create T "upkeep: no report from the 2033-05-17T23:33:19Z run" label=L "The daily upkeep run started at 2033-05-17T23:33:19Z left no report on the upkeep issue. Mac-side log: ~/.factory/upkeep/lab-*.log. Check the Antigravity remote agent run." ? [log upkeep: no report from the 2033-05-17T23:33:19Z run, alert filed; write /d/upkeep/lab.checked `+started+"\n] : [log upkeep: missing-report alert failed]")
}
