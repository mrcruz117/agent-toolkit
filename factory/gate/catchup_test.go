package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDecideCatchUp(t *testing.T) {
	on := cfg
	on.CatchUp = true
	none := &Status{State: "none"}
	f := fakePR{status: none, base: "b", ticket: "TES-1", rounds: 1, passed: "aaaaaaaaaa"}
	last := func(c Config, f fakePR, pr PR) string {
		as := decidePR(c, now, pr, f)
		return keys(as[len(as)-1])
	}
	if got := last(on, f, feat); !strings.HasPrefix(got, "catch-up #7 round 2") {
		t.Error(got)
	}
	if got := last(cfg, f, feat); !strings.HasPrefix(got, "review #7") {
		t.Errorf("switched off: %s", got)
	}
	asked := feat
	asked.Labels = []string{"rereview"}
	if got := last(on, f, asked); strings.Contains(got, "catch-up") || !strings.Contains(got, "review #7") {
		t.Errorf("rereview: %s", got)
	}
}

func TestCatchUp(t *testing.T) {
	for _, tc := range []struct {
		name, change string
		status       string
		check        string
		want, not    string
	}{
		{"clean merge, tests pass", "merge", "success PASS", "grep -q dev2 dev.txt && grep -q mine pr.txt && [ -z \"$(ls -A \"$HOME\")\" ]", "merged (squash)", "REVIEW"},
		{"caught up twice", "merge2", "success PASS", "true", "merged (squash)", "REVIEW"},
		{"tests fail", "merge", "success PASS", "echo boom; exit 1", "tests FAIL", "merged"},
		{"tests hang", "merge", "success PASS", "sleep 60 & sleep 60", "REVIEW", "merged"},
		{"ordinary commit", "commit", "success PASS", "true", "REVIEW", "catch-up"},
		{"commit after the merge", "merge+commit", "success PASS", "true", "REVIEW", "catch-up"},
		{"edit inside the merge", "evil", "success PASS", "true", "REVIEW", "merged"},
		{"conflict fixed by hand", "conflict", "success PASS", "true", "REVIEW", "merged"},
		{"merge of another branch", "other", "success PASS", "true", "REVIEW", "merged"},
		{"last verdict failed", "merge", "failure FAIL", "true", "REVIEW", "catch-up"},
		{"re-review was asked", "merge", "error Re-review requested", "true", "REVIEW", "catch-up"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			git := func(args ...string) string {
				cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
				out, err := cmd.CombinedOutput()
				if err != nil && args[0] != "merge" {
					t.Fatalf("git %v: %s", args, out)
				}
				return strings.TrimSpace(string(out))
			}
			put := func(file, text string) { os.WriteFile(filepath.Join(dir, file), []byte(text), 0o644) }
			commit := func(file, text string) string {
				put(file, text)
				git("add", "-A")
				git("commit", "-q", "-m", file)
				return git("rev-parse", "HEAD")
			}
			git("init", "-q", "-b", "dev")
			commit("dev.txt", "dev1\n")
			git("checkout", "-q", "-b", "pr")
			passed := commit("pr.txt", "mine\n")
			if tc.change == "conflict" {
				passed = commit("dev.txt", "mine\n")
			}
			git("checkout", "-q", "dev")
			commit("dev.txt", "dev2\n")
			git("checkout", "-q", "-b", "other")
			commit("other.txt", "other\n")
			git("checkout", "-q", "pr")
			switch tc.change {
			case "commit":
				commit("pr.txt", "more\n")
			case "evil":
				git("merge", "-q", "--no-commit", "--no-ff", "dev")
				commit("pr.txt", "sneaky\n")
			case "conflict":
				git("merge", "-q", "dev")
				commit("dev.txt", "both\n")
			case "other":
				git("merge", "-q", "--no-edit", "--no-ff", "other")
			default:
				git("merge", "-q", "--no-edit", "--no-ff", "dev")
			}
			if tc.change == "merge+commit" {
				commit("pr.txt", "more\n")
			}
			if tc.change == "merge2" {
				git("checkout", "-q", "dev")
				commit("dev.txt", "dev3\n")
				git("checkout", "-q", "pr")
				git("merge", "-q", "--no-edit", "--no-ff", "dev")
			}
			head := git("rev-parse", "HEAD")

			f := &fakeAPI{reply: func(m, p, b string) (int, string) {
				sha := filepath.Base(p)
				switch {
				case strings.Contains(p, "/git/commits/"):
					var ps []string
					for _, s := range strings.Fields(git("rev-list", "--parents", "-n", "1", sha))[1:] {
						ps = append(ps, fmt.Sprintf(`{"sha":%q}`, s))
					}
					return 200, `{"parents":[` + strings.Join(ps, ",") + `]}`
				case m == "GET" && strings.HasSuffix(p, "/statuses"):
					if strings.Contains(p, passed) {
						state, desc, _ := strings.Cut(tc.status, " ")
						return 200, fmt.Sprintf(`[{"state":%q,"description":%q,"context":"codex-review","creator":{"login":"[bot]"}}]`, state, desc)
					}
					return 200, "[]"
				case strings.Contains(p, "/compare/"):
					return 200, `{"behind_by":0,"merge_base_commit":{"sha":"base1"}}`
				case m == "GET" && (strings.HasSuffix(p, "/files") || strings.HasSuffix(p, "/comments") || strings.HasSuffix(p, "/reviews") || strings.HasSuffix(p, "/pulls")):
					return 200, "[]"
				case strings.HasPrefix(p, "/repos/own/lab/issues/"):
					return 200, `{"number":1,"title":"t","body":"b"}`
				}
				return 200, "{}"
			}}
			r, _ := testRunner(t, f)
			old := catchUpLimit
			catchUpLimit = 10 * time.Second
			if tc.name == "tests hang" {
				catchUpLimit = time.Second
			}
			defer func() { catchUpLimit = old }()
			r.w.origin, r.w.c.Tracker, r.w.c.ReviewsAtOnce = dir, "github", 2
			r.w.c.CatchUp, r.w.c.Check = true, tc.check
			writeFile(r.w.c.bumpedFile(8), "8 1\n")
			var logs []string
			r.log = func(s string) { logs = append(logs, s) }
			r.review = func(a Review) (ReviewResult, bool) { logs = append(logs, "REVIEW"); return ReviewResult{}, false }
			r.catchUp = func(a CatchUp) (CatchUpResult, bool) {
				return r.vendor.runCatchUp(r, a, func() bool { return true })
			}
			runPRs(r, []PR{{N: 8, SHA: head, Base: "dev", Head: "pr", Body: "Ticket: #1"}}, func() bool { return true })
			all := strings.Join(logs, "\n")
			if !strings.Contains(all, tc.want) || strings.Contains(all, tc.not) {
				t.Errorf("logs:\n%s", all)
			}
			t.Log(all)
			posted := strings.Join(f.calls, "\n")
			if failed := strings.Contains(posted, "boom") && strings.Contains(posted, "VERDICT: FAIL"); failed != (tc.name == "tests fail") {
				t.Errorf("failure posted: %v", failed)
			}
			if tc.want != "REVIEW" && r.w.c.bumped(8) {
				t.Error("stamp left")
			}
			if left, _ := filepath.Glob(filepath.Join(r.w.c.Dir, "catchup", "*-pr*")); len(left) > 0 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}

func TestFetchCopy(t *testing.T) {
	l := &lab{t: t, dir: t.TempDir(), statuses: map[string][]map[string]any{}}
	l.git("init", "-q", "-b", "dev")
	l.git("commit", "-q", "--allow-empty", "-m", "start")
	l.git("checkout", "-q", "-b", "pr")
	c := cfg
	c.Dir = t.TempDir()
	copyDir := filepath.Join(c.Dir, "catchup", "lab.git")
	os.MkdirAll(filepath.Dir(copyDir), 0o755)
	get := func(i int) error {
		l.commit("pr", "pr.txt", fmt.Sprint(i))
		repo := filepath.Join(c.Dir, fmt.Sprint(i))
		if err := fetchCopy(c, l.dir, repo, l.git("rev-parse", "pr"), cleanEnv()); err != nil {
			return err
		}
		out, err := exec.Command("git", "-C", repo, "show", l.git("rev-parse", "pr")+":pr.txt").CombinedOutput()
		if err != nil || string(out) != fmt.Sprint(i) {
			t.Fatalf("%d: %s %v", i, out, err)
		}
		return nil
	}
	if err := get(1); err != nil {
		t.Fatal(err)
	}
	head, _ := os.Stat(filepath.Join(copyDir, "HEAD"))
	l.git("commit", "-q", "--amend", "-m", "rewritten")
	if err := get(2); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.Stat(filepath.Join(copyDir, "HEAD")); !os.SameFile(head, again) {
		t.Error("the copy was made again")
	}
	old := fetchLimit
	fetchLimit = time.Millisecond
	defer func() { fetchLimit = old }()
	if err := get(3); err == nil || !strings.Contains(err.Error(), "did not finish in 1ms") {
		t.Errorf("no limit: %v", err)
	}
	fetchLimit = old
	if err := get(4); err != nil {
		t.Errorf("after a stopped download: %v", err)
	}
}

func TestFetchTidiesBeforeTheClone(t *testing.T) {
	l := &lab{t: t, dir: t.TempDir(), statuses: map[string][]map[string]any{}}
	l.git("init", "-q", "-b", "dev")
	l.git("commit", "-q", "--allow-empty", "-m", "start")
	c := cfg
	c.Dir = t.TempDir()
	os.MkdirAll(filepath.Join(c.Dir, "catchup"), 0o755)
	trace := filepath.Join(c.Dir, "trace")
	if err := fetchCopy(c, l.dir, filepath.Join(c.Dir, "repo"), l.git("rev-parse", "dev"), append(cleanEnv(), "GIT_TRACE="+trace)); err != nil {
		t.Fatal(err)
	}
	out := readTrim(trace)
	if !strings.Contains(out, "maintenance run --auto") || !strings.Contains(out, "--no-detach") || strings.Contains(out, " --detach") {
		t.Errorf("git tidies the copy in the background:\n%s", out)
	}
}

func TestBrokenCloneIsNotAConflict(t *testing.T) {
	l := &lab{t: t, dir: t.TempDir(), statuses: map[string][]map[string]any{}}
	l.git("init", "-q", "-b", "dev")
	l.git("commit", "-q", "--allow-empty", "-m", "start")
	l.commit("dev", "a.txt", "1")
	l.git("checkout", "-q", "-b", "pr")
	l.commit("pr", "b.txt", "1")
	passed := l.git("rev-parse", "pr")
	l.commit("dev", "a.txt", "2")
	l.git("checkout", "-q", "pr")
	l.git("merge", "-q", "--no-edit", "dev")
	sha := l.git("rev-parse", "pr")
	git := func(args ...string) (string, error) {
		out, err := exec.Command("git", append([]string{"-C", l.dir}, args...)...).Output()
		return strings.TrimSpace(string(out)), err
	}
	if why, err := onlyCleanMerges(git, sha, passed, "dev"); why != "" || err != nil {
		t.Fatalf("clean merge: %q %v", why, err)
	}
	tree := l.git("rev-parse", "dev^{tree}")
	if err := os.Remove(filepath.Join(l.dir, ".git", "objects", tree[:2], tree[2:])); err != nil {
		t.Fatal(err)
	}
	if why, err := onlyCleanMerges(git, sha, passed, "dev"); why != "" || err == nil {
		t.Errorf("missing object: %q %v", why, err)
	}
	a := CatchUp{PR: PR{N: 1, SHA: sha}, Fixed: true}
	one := cfg
	one.OneReview = true
	for _, act := range afterCatchUp(one, a, CatchUpResult{Review: "git merge-tree"}) {
		if _, ok := act.(Try); ok {
			t.Error("fixed was removed")
		}
	}
}
