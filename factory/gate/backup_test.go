package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPickReviewer(t *testing.T) {
	for _, tc := range []struct {
		name, reviewer, backup, head string
		out                          bool
		want                         string
	}{
		{"default", "codex", "", "claude/x", true, "Codex"},
		{"codex has room", "codex", "gemini", "claude/x", false, "Codex"},
		{"codex is out", "codex", "gemini", "claude/x", true, "Gemini"},
		{"codex is out, gemini wrote it", "codex", "gemini", "gemini/x", true, ""},
		{"gemini first", "gemini", "", "claude/x", false, "Gemini"},
		{"gemini first, gemini wrote it", "gemini", "", "gemini/x", false, "Codex"},
	} {
		c := Config{Reviewer: tc.reviewer, Backup: tc.backup}
		if got := pickReviewer(c, tc.head, func() bool { return tc.out }); got != tc.want {
			t.Errorf("%s: %q", tc.name, got)
		}
	}
}

func TestBackupReview(t *testing.T) {
	origin := t.TempDir()
	git := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", origin, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "dev")
	git("commit", "-q", "--allow-empty", "-m", "base")
	git("checkout", "-q", "-b", "claude/x")
	os.WriteFile(filepath.Join(origin, "pr.txt"), []byte("mine\n"), 0o644)
	git("add", "-A")
	git("commit", "-q", "-m", "pr")
	head := git("rev-parse", "HEAD")

	for _, tc := range []struct {
		name, limits, agy, branch, want string
	}{
		{"codex has room", `{"primary":{"usedPercent":99}}`, "exit 1", "claude/x", "**Codex review** (round 1, [session](https://chatgpt.com/local/th), commit `X`)\n\nVERDICT: PASS"},
		{"codex is out", `{"primary":{"usedPercent":100}}`, `[ ! -e pr.txt ] && cd repo && [ -f pr.txt ] && git rev-parse -q --verify origin/dev >/dev/null && echo '{"conversation_id":"g1","status":"SUCCESS","response":"Bad [x.sh](file:///Users/me/x.sh#L3).\nVERDICT: FAIL\n"}'`, "claude/x", "**Gemini review** (round 1, commit `X`)\n\nBad x.sh.\nVERDICT: FAIL"},
		{"the gate runs the tests", `{"primary":{"usedPercent":100}}`, `case "$*" in *"It failed. The end of its output:"*boom*) v=FAIL ;; *) v=PASS ;; esac; case "$*" in *skip-permissions*) v=OPEN ;; *'"agentMode":""'*proceed-in-sandbox*) ;; *) v=OPEN ;; esac; echo "{\"status\":\"SUCCESS\",\"response\":\"VERDICT: $v\"}"`, "claude/x", "**Gemini review** (round 1, commit `X`)\n\nVERDICT: FAIL"},
		{"the tests hang", `{"primary":{"usedPercent":100}}`, `echo '{"status":"SUCCESS","response":"VERDICT: FAIL"}'`, "claude/x", "**Gemini review** (round 1, commit `X`)\n\nGemini ended without an answer."},
		{"gemini breaks", `{"primary":{"usedPercent":100}}`, "exit 1", "claude/x", "**Gemini review** (round 1, commit `X`)\n\nGemini ended without an answer."},
		{"gemini hangs", `{"primary":{"usedPercent":100}}`, "sleep 30 & sleep 30", "claude/x", "**Gemini review** (round 1, commit `X`)\n\nGemini ended without an answer."},
		{"gemini wrote it", `{"primary":{"usedPercent":100}}`, "exit 1", "gemini/x", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeAPI{reply: func(m, p, b string) (int, string) {
				if m == "GET" && (strings.HasSuffix(p, "/reviews") || strings.HasSuffix(p, "/comments")) {
					return 200, "[]"
				}
				return 200, "{}"
			}}
			r, _ := testRunner(t, f)
			codex, agy := filepath.Join(r.w.c.Dir, "codex"), filepath.Join(r.w.c.Dir, "agy")
			os.WriteFile(codex, []byte(`#!/bin/bash
if [ "$1" = app-server ]; then
  read; echo '{"id":0,"result":{}}'; read; read; echo '{"id":1,"result":{"rateLimits":`+tc.limits+`}}'; sleep 30
fi
cat >/dev/null
echo '{"type":"thread.started","thread_id":"th"}'
echo '{"type":"item.completed","item":{"phase":"final_answer","text":"VERDICT: PASS"}}'
`), 0o755)
			os.WriteFile(agy, []byte("#!/bin/bash\n"+tc.agy+"\n"), 0o755)
			c := &r.w.c
			c.Reviewer, c.Backup, c.Codex, c.Agy, c.ReviewTimeout = "codex", "gemini", codex, agy, 3*time.Second
			if tc.name == "the gate runs the tests" {
				c.Check = "echo boom; exit 1"
			}
			if tc.name == "the tests hang" {
				defer func(d time.Duration) { catchUpLimit = d }(catchUpLimit)
				catchUpLimit, c.Check = time.Second, "sleep 60"
			}
			c.Name = strings.ReplaceAll(tc.name, " ", "-")
			r.w.origin = origin
			r.w.mu.Lock()
			defer r.w.mu.Unlock()
			pr := PR{N: 7, SHA: head, Base: "dev", Head: tc.branch, Body: "Ticket: TES-1"}
			start := time.Now()
			res, ok := r.vendor.runReview(r, Review{pr, "TES-1", 1}, func() bool { return true })
			if d := time.Since(start); d > 15*time.Second {
				t.Errorf("took %v", d)
			}
			if res.CutOff != (tc.name == "gemini hangs") {
				t.Errorf("cut off: %v", res.CutOff)
			}
			got := ""
			if ok {
				got = afterReview(*c, pr, 1, res)[0].(PostReview).Body
			}
			if want := strings.ReplaceAll(tc.want, "`X`", "`"+short(head)+"`"); got != want {
				t.Errorf("got %q\nwant %q", got, want)
			}
			if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "gate-"+c.Name+"-review7-*")); left != nil {
				t.Errorf("left %v", left)
			}
		})
	}
}
