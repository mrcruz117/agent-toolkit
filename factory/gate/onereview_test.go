package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type lab struct {
	t        *testing.T
	dir      string
	head     string
	behind   bool
	labels   []string
	events   []map[string]any
	pushes   []map[string]any
	reviews  []map[string]any
	statuses map[string][]map[string]any
	merged   string
}

func at(min int) string { return time.Unix(1900000000+int64(min)*60, 0).UTC().Format(time.RFC3339) }

func (l *lab) git(args ...string) string {
	out, err := exec.Command("git", append([]string{"-C", l.dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
	if err != nil {
		l.t.Fatalf("git %v: %s", args, out)
	}
	return strings.TrimSpace(string(out))
}

func (l *lab) commit(branch, file, text string) {
	l.git("checkout", "-q", branch)
	os.WriteFile(filepath.Join(l.dir, file), []byte(text), 0o644)
	l.git("add", "-A")
	l.git("commit", "-q", "-m", file)
}

func (l *lab) pushed(min int, by string) {
	l.head = l.git("rev-parse", "pr")
	l.pushes = append([]map[string]any{{"timestamp": at(min), "after": l.head, "actor": map[string]string{"login": by}}}, l.pushes...)
}

func (l *lab) mergeDev(min int, by string) {
	l.git("checkout", "-q", "pr")
	l.git("merge", "-q", "--no-edit", "--no-ff", "dev")
	l.behind = false
	l.pushed(min, by)
}

func (l *lab) conflict(min int) {
	l.commit("dev", "pr.txt", "theirs\n")
	l.git("checkout", "-q", "pr")
	exec.Command("git", "-C", l.dir, "-c", "user.name=t", "-c", "user.email=t@t", "merge", "-q", "dev").Run()
	os.WriteFile(filepath.Join(l.dir, "pr.txt"), []byte("both\n"), 0o644)
	l.git("commit", "-q", "-a", "-m", "solved by hand")
	l.pushed(min, "own")
}

func (l *lab) fix(min int) {
	l.commit("pr", "pr.txt", fmt.Sprintf("fix %d\n", min))
	l.pushed(min, "own")
}

func (l *lab) label(min int) {
	l.labels = append(l.labels, "fixed")
	l.events = append(l.events, map[string]any{"event": "labeled", "created_at": at(min), "label": map[string]string{"name": "fixed"}})
}

func (l *lab) verdict(min int, state, desc, body string) {
	l.reviews = append(l.reviews, map[string]any{"body": "**Codex review** (round)\n\n" + body, "submitted_at": at(min), "user": map[string]string{"login": "[bot]"}})
	l.setStatus(l.head, state, desc)
}

func (l *lab) setStatus(sha, state, desc string) {
	l.statuses[sha] = append([]map[string]any{{"state": state, "description": desc, "context": "codex-review", "updated_at": at(0), "creator": map[string]string{"login": "[bot]"}}}, l.statuses[sha]...)
}

func (l *lab) reply(m, p, b string) (int, string) {
	js := func(v any) (int, string) { out, _ := json.Marshal(v); return 200, string(out) }
	var in map[string]any
	json.Unmarshal([]byte(b), &in)
	last := filepath.Base(p)
	switch {
	case strings.Contains(p, "/git/commits/"):
		var ps []map[string]string
		for _, s := range strings.Fields(l.git("rev-list", "--parents", "-n", "1", last))[1:] {
			ps = append(ps, map[string]string{"sha": s})
		}
		return js(map[string]any{"parents": ps})
	case m == "POST" && strings.Contains(p, "/statuses/"):
		l.setStatus(last, in["state"].(string), in["description"].(string))
	case strings.HasSuffix(p, "/statuses"):
		return js(slices.Concat([]map[string]any{}, l.statuses[filepath.Base(filepath.Dir(p))]))
	case strings.Contains(p, "/compare/"):
		n := 0
		if l.behind {
			n = 1
		}
		return js(map[string]any{"behind_by": n, "merge_base_commit": map[string]string{"sha": "base1"}})
	case strings.HasSuffix(p, "/update-branch"):
		l.mergeDev(500, "[bot]")
	case strings.HasSuffix(p, "/merge"):
		if in["sha"] != l.head {
			return 409, "{}"
		}
		l.merged = l.head
	case m == "DELETE" && strings.HasSuffix(p, "/labels/fixed"):
		if !slices.Contains(l.labels, "fixed") {
			return 404, "{}"
		}
		l.labels = nil
	case strings.HasSuffix(p, "/activity"):
		return js(l.pushes)
	case strings.HasSuffix(p, "/events"):
		return js(l.events)
	case m == "GET" && strings.HasSuffix(p, "/reviews"):
		return js(slices.Concat([]map[string]any{}, l.reviews))
	case m == "GET" && (strings.HasSuffix(p, "/files") || strings.HasSuffix(p, "/comments") || strings.HasSuffix(p, "/pulls")):
		return 200, "[]"
	case m == "GET" && strings.HasSuffix(p, "/pulls/8"):
		ls := []map[string]string{}
		for _, n := range l.labels {
			ls = append(ls, map[string]string{"name": n})
		}
		return js(map[string]any{"head": map[string]string{"sha": l.head}, "labels": ls})
	case strings.HasPrefix(p, "/repos/own/lab/issues/"):
		return 200, `{"number":1,"title":"t","body":"b"}`
	}
	return 200, "{}"
}

func TestOneReview(t *testing.T) {
	const fail, pass = "x\n\nVERDICT: FAIL", "x\n\nVERDICT: PASS"
	failed := func(l *lab) { l.verdict(10, "failure", "FAIL", fail) }
	for _, tc := range []struct {
		name   string
		off    bool
		check  string
		extra  string
		do     func(*lab)
		merged bool
		want   string
		not    string
	}{
		{name: "never reviewed", do: func(l *lab) {}, want: "REVIEW", not: "catch-up"},
		{name: "labelled but never reviewed", do: func(l *lab) { l.label(5) }, want: "REVIEW", not: "catch-up"},
		{name: "review without an answer is not one", do: func(l *lab) { l.verdict(10, "error", "No verdict on the last line", noAnswer) }, want: "REVIEW", not: "catch-up"},
		{name: "fix without the label", do: func(l *lab) { failed(l); l.fix(20) }, want: "waits for the label", not: "REVIEW"},
		{name: "failed and nothing done", do: failed, not: "#8"},
		{name: "fix, then label", do: func(l *lab) { failed(l); l.fix(20); l.label(30) }, merged: true, want: "tests pass", not: "REVIEW"},
		{name: "answered without a push, then label", do: func(l *lab) { failed(l); l.label(30) }, merged: true, want: "tests pass", not: "REVIEW"},
		{name: "label, then push", do: func(l *lab) { failed(l); l.fix(20); l.label(30); l.fix(40) }, want: "pushed after", not: "catch-up"},
		{name: "label and push in the same second", do: func(l *lab) { failed(l); l.fix(20); l.label(20) }, want: "pushed after", not: "catch-up"},
		{name: "push the log does not show yet", do: func(l *lab) { failed(l); l.fix(20); l.label(30); l.fix(40); l.pushes = l.pushes[1:] }, want: "changed after", not: "tests pass"},
		{name: "label again after the push", do: func(l *lab) { failed(l); l.label(30); l.fix(40); l.label(50) }, merged: true, want: "tests pass", not: "REVIEW"},
		{name: "label from before the verdict", do: func(l *lab) { l.label(5); failed(l) }, want: "before the review ended", not: "catch-up"},
		{name: "gate merged dev after the label", do: func(l *lab) { failed(l); l.fix(20); l.label(30); l.mergeDev(40, "[bot]") }, merged: true, want: "tests pass", not: "REVIEW"},
		{name: "behind dev", check: "grep -q dev2 dev.txt && grep -q fix pr.txt", do: func(l *lab) { failed(l); l.fix(20); l.label(30); l.behind = true }, merged: true, want: "updated from dev", not: "REVIEW"},
		{name: "tests fail", check: "echo boom; exit 1", do: func(l *lab) { failed(l); l.fix(20); l.label(30) }, want: "tests FAIL", not: "REVIEW"},
		{name: "tests hang", check: "sleep 60", do: func(l *lab) { failed(l); l.fix(20); l.label(30) }, want: "tests FAIL", not: "REVIEW"},
		{name: "label removed while testing", check: "touch ../../../started; sleep 1", do: func(l *lab) { failed(l); l.fix(20); l.label(30) }, want: "no longer holds", not: "REVIEW"},
		{name: "re-review asked", extra: "rereview", do: func(l *lab) { failed(l); l.fix(20) }, want: "waits for the label", not: "REVIEW"},
		{name: "many failed rounds", do: func(l *lab) {
			failed(l)
			failed(l)
			failed(l)
			failed(l)
			l.fix(20)
			l.label(30)
		}, merged: true, want: "tests pass", not: "parked"},
		{name: "many failed rounds, no label", do: func(l *lab) { failed(l); failed(l); failed(l); failed(l) }, not: "parked"},
		{name: "passed, clean merge", do: func(l *lab) { l.verdict(10, "success", "PASS", pass); l.mergeDev(20, "[bot]") }, merged: true, want: "tests pass", not: "REVIEW"},
		{name: "passed, then changed", do: func(l *lab) { l.verdict(10, "success", "PASS", pass); l.fix(20) }, want: "waits for the label", not: "REVIEW"},
		{name: "passed, conflict solved by hand", do: func(l *lab) { l.verdict(10, "success", "PASS", pass); l.conflict(20) }, want: "waits for the label", not: "REVIEW"},
		{name: "passed, conflict solved by hand, then label", do: func(l *lab) { l.verdict(10, "success", "PASS", pass); l.conflict(20); l.label(30) }, merged: true, want: "labelled fixed at", not: "waits"},
		{name: "the same, already waiting for the label", do: func(l *lab) {
			l.verdict(10, "success", "PASS", pass)
			l.conflict(20)
			l.setStatus(l.head, "error", needsFixed)
			l.label(30)
		}, merged: true, want: "labelled fixed at", not: "waits"},
		{name: "the same, then the gate merged dev", do: func(l *lab) {
			l.verdict(10, "success", "PASS", pass)
			l.conflict(20)
			l.label(30)
			l.commit("dev", "dev.txt", "dev3\n")
			l.mergeDev(40, "[bot]")
		}, merged: true, want: "labelled fixed at", not: "waits"},
		{name: "waiting, label older than the push", do: func(l *lab) {
			l.verdict(10, "success", "PASS", pass)
			l.label(15)
			l.conflict(20)
			l.setStatus(l.head, "error", needsFixed)
		}, want: "pushed after", not: "catch-up"},
		{name: "passed, clean merge, old label", do: func(l *lab) { l.verdict(10, "success", "PASS", pass); l.label(5); l.mergeDev(20, "[bot]") }, merged: true, want: "passed at", not: "removed"},
		{name: "switched off again", off: true, do: func(l *lab) { failed(l); l.fix(20); l.label(30); l.setStatus(l.head, "error", needsFixed) }, want: "REVIEW", not: "catch-up"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &lab{t: t, dir: t.TempDir(), statuses: map[string][]map[string]any{}}
			l.git("init", "-q", "-b", "dev")
			l.git("commit", "-q", "--allow-empty", "-m", "start")
			l.commit("dev", "dev.txt", "dev1\n")
			l.git("checkout", "-q", "-b", "pr")
			l.commit("pr", "pr.txt", "mine\n")
			l.pushed(0, "own")
			l.commit("dev", "dev.txt", "dev2\n")
			tc.do(l)
			f := &fakeAPI{reply: l.reply}
			r, _ := testRunner(t, f)
			old := catchUpLimit
			catchUpLimit = 10 * time.Second
			if tc.name == "tests hang" {
				catchUpLimit = time.Second
			}
			defer func() { catchUpLimit = old }()
			c := &r.w.c
			r.w.origin, c.Tracker, c.ReviewsAtOnce, c.CatchUp, c.OneReview, c.Check = l.dir, "github", 2, true, !tc.off, tc.check
			if c.Check == "" {
				c.Check = "true"
			}
			var logs []string
			r.log = func(s string) { logs = append(logs, s) }
			r.review = func(a Review) (ReviewResult, bool) { logs = append(logs, "REVIEW"); return ReviewResult{}, false }
			r.catchUp = func(a CatchUp) (CatchUpResult, bool) {
				res, ok := r.vendor.runCatchUp(r, a, func() bool { return true })
				if tc.name == "label removed while testing" {
					l.labels = nil
				}
				return res, ok
			}
			pr := PR{N: 8, SHA: l.head, Base: "dev", Head: "pr", Body: "Ticket: #1", Labels: slices.Clone(l.labels)}
			if tc.extra != "" {
				pr.Labels = append(pr.Labels, tc.extra)
			}
			runPRs(r, []PR{pr}, func() bool { return true })
			all := strings.Join(logs, "\n")
			if !strings.Contains(all, tc.want) || strings.Contains(all, tc.not) || (l.merged != "") != tc.merged {
				t.Errorf("merged %q, logs:\n%s", l.merged, all)
			}
			if strings.Contains(all, "tests FAIL") && len(l.labels) > 0 {
				t.Error("label left after failed tests")
			}
			if !tc.merged && tc.want != "REVIEW" {
				logs = nil
				pr.SHA, pr.Labels = l.head, l.labels
				runPRs(r, []PR{pr}, func() bool { return true })
				if len(logs) > 0 || l.merged != "" {
					t.Errorf("next pass, merged %q:\n%s", l.merged, strings.Join(logs, "\n"))
				}
			}
		})
	}
}
