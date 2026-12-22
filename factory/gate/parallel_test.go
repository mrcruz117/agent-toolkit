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
