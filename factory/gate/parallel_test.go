package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestReviewsAtOnce(t *testing.T) {
	var mu sync.Mutex
	behind := 0
	f := &fakeAPI{reply: func(m, p, b string) (int, string) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasSuffix(p, "/statuses") || strings.HasSuffix(p, "/files") || strings.HasSuffix(p, "/comments") || strings.HasSuffix(p, "/reviews"):
			if m == "GET" {
				return 200, "[]"
			}
		case strings.Contains(p, "/compare/"):
			return 200, fmt.Sprintf(`{"behind_by":%d,"merge_base_commit":{"sha":"base1"}}`, behind)
		case strings.HasSuffix(p, "/merge"):
			behind++
		case strings.HasPrefix(p, "/repos/own/lab/issues/"):
			return 200, `{"number":1,"title":"t","body":"b"}`
		}
		return 200, "{}"
	}}
	r, _ := testRunner(t, f)
	dir := r.w.c.Dir
	codex := filepath.Join(dir, "codex")
	os.WriteFile(codex, []byte(`#!/bin/bash
cat > /dev/null
touch "`+dir+`/run.$$"
for i in $(seq 100); do [ $(ls "`+dir+`" | grep -c '^run\.') -ge 2 ] && break; sleep 0.05; done
[ $(ls "`+dir+`" | grep -c '^run\.') -ge 2 ] || exit 1
echo '{"type":"thread.started","thread_id":"th"}'
echo '{"type":"item.completed","item":{"phase":"final_answer","text":"VERDICT: PASS"}}'
`), 0o755)
	r.w.c.Codex, r.w.c.ReviewsAtOnce, r.w.c.ReviewTimeout, r.w.c.Tracker = codex, 2, time.Minute, "github"
	var logs []string
	r.log = func(s string) { logs = append(logs, s) }
	r.review = func(a Review) (ReviewResult, bool) { return r.vendor.runReview(r, a, func() bool { return true }) }
	var prs []PR
	for _, n := range []int{8, 7} {
		prs = append(prs, PR{N: n, SHA: fmt.Sprintf("%d%s", n, sha), Base: "dev", Head: fmt.Sprintf("b%d", n), Body: "Ticket: #1"})
	}
	runPRs(r, prs, func() bool { return true })
	count := func(part string) int {
		return len(slices.DeleteFunc(slices.Clone(logs), func(l string) bool { return !strings.Contains(l, part) }))
	}
	if count("review start") != 2 || count("VERDICT: PASS") != 2 || count("merged (squash)") != 1 || count("updated from dev (was 1 behind)") != 1 {
		t.Errorf("logs:\n%s", strings.Join(logs, "\n"))
	}
}

func TestReviewCutOff(t *testing.T) {
	r, _ := testRunner(t, &fakeAPI{reply: func(m, p, b string) (int, string) {
		if m == "GET" && (strings.HasSuffix(p, "/reviews") || strings.HasSuffix(p, "/comments")) {
			return 200, "[]"
		}
		return 200, "{}"
	}})
	codex := filepath.Join(r.w.c.Dir, "codex")
	os.WriteFile(codex, []byte("#!/bin/bash\necho '{\"type\":\"thread.started\",\"thread_id\":\"th\"}'\nexec sleep 30\n"), 0o755)
	r.w.c.Codex, r.w.c.ReviewTimeout, r.w.c.ReviewRetry = codex, time.Second, 2*time.Second
	var logs []string
	r.log = func(s string) { logs = append(logs, s) }
	r.review = func(a Review) (ReviewResult, bool) { return r.vendor.runReview(r, a, func() bool { return true }) }
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	r.run([]Action{Review{feat, "TES-1", 1}})
	if s, _ := readStamped(r.w.c.cutFile(7)); s.N != 1 || strings.Contains(strings.Join(logs, "\n"), "parked") {
		t.Fatalf("first cut-off: %+v\n%s", s, strings.Join(logs, "\n"))
	}
	start := time.Now()
	r.run([]Action{Review{feat, "TES-1", 1}})
	if d := time.Since(start); d < 2*time.Second {
		t.Errorf("retry had only %v", d)
	}
	if _, ok := readStamped(r.w.c.cutFile(7)); ok || logs[len(logs)-1] != "#7 parked: review cut off twice" {
		t.Errorf("second cut-off:\n%s", strings.Join(logs, "\n"))
	}
	got := keys(afterReview(r.w.c, feat, 1, ReviewResult{Answer: "VERDICT: FAIL", Cuts: 1})...)
	if !strings.Contains(got, "rm "+r.w.c.cutFile(7)) {
		t.Errorf("a verdict did not clear the count: %s", got)
	}
}

func TestNextLabel(t *testing.T) {
	for _, tc := range []struct {
		name   string
		behind int
		want   string
	}{
		{"up to date", 0, "review 6, review 4, review 9, review 5"},
		{"behind", 1, "update 6, update 4"},
	} {
		var did []string
		f := &fakeAPI{reply: func(m, p, b string) (int, string) {
			switch {
			case m == "GET" && (strings.HasSuffix(p, "/statuses") || strings.HasSuffix(p, "/files") || strings.HasSuffix(p, "/comments") || strings.HasSuffix(p, "/reviews")):
				return 200, "[]"
			case strings.Contains(p, "/compare/"):
				return 200, fmt.Sprintf(`{"behind_by":%d,"merge_base_commit":{"sha":"base1"}}`, tc.behind)
			case strings.HasSuffix(p, "/update-branch"):
				did = append(did, "update "+strings.Split(p, "/")[5])
			case strings.HasPrefix(p, "/repos/own/lab/issues/"):
				return 200, `{"number":1,"title":"t","body":"b"}`
			}
			return 200, "{}"
		}}
		r, _ := testRunner(t, f)
		r.log = func(string) {}
		r.w.c.Tracker, r.w.c.ReviewsAtOnce = "github", 2
		r.review = func(a Review) (ReviewResult, bool) {
			did = append(did, fmt.Sprintf("review %d", a.PR.N))
			return ReviewResult{}, false
		}
		var prs []PR
		for _, n := range []int{9, 6, 5, 4} {
			pr := PR{N: n, SHA: fmt.Sprintf("%d%s", n, sha), Base: "dev", Head: fmt.Sprintf("b%d", n), Body: "Ticket: #1"}
			if n%2 == 0 {
				pr.Labels = []string{"next"}
			}
			prs = append(prs, pr)
		}
		runPRs(r, prs, func() bool { return true })
		if got := strings.Join(did, ", "); got != tc.want {
			t.Errorf("%s: %s", tc.name, got)
		}
	}
}
