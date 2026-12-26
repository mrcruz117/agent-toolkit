package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLateReview(t *testing.T) {
	const reviewed, active = "1111111aaaa", "active"
	for _, tc := range []struct {
		name, answer string
		parents      map[string][]string
		head         string
		started      time.Duration
		oneReview    bool
		want         []string
		fresh        bool
	}{
		{"a late FAIL is posted for the commit it read", "Broken.\\n\\nVERDICT: FAIL", nil, reviewed, 50 * time.Minute, false, []string{"#7 review end 1111111 3000s VERDICT: FAIL (late answer)", "status " + reviewed + " failure FAIL"}, false},
		{"a FAIL counts after a merge from dev", "VERDICT: FAIL", map[string][]string{sha: {reviewed, "dev"}}, sha, 5 * time.Hour, true, []string{"#7 review end 1111111 18000s VERDICT: FAIL (late answer)", "status " + sha + " failure FAIL"}, false},
		{"a PASS after a merge from dev goes to the tests", "VERDICT: PASS", map[string][]string{sha: {reviewed, "dev"}}, sha, 50 * time.Minute, true, []string{"status " + reviewed + " success PASS", "tests of " + sha + " passed at " + reviewed}, false},
		{"a review that still runs is looked at again", active, nil, reviewed, 50 * time.Minute, false, []string{"#7 review of 1111111 is still running, thread=old", "status " + reviewed + " error The review is still running; looking again"}, false},
		{"after an hour a new review starts", active, nil, reviewed, 61 * time.Minute, false, []string{"#7 review end 1111111 0s VERDICT: PASS"}, true},
		{"no verdict means a new review", "Sorry, I stopped.", nil, reviewed, 50 * time.Minute, false, []string{"#7 review end 1111111 0s VERDICT: PASS"}, true},
		{"the author's own commit means a new review", "VERDICT: FAIL", map[string][]string{sha: {reviewed}}, sha, 50 * time.Minute, true, []string{"#7 review end abcdef0 0s VERDICT: PASS"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			r, _ := testRunner(t, &fakeAPI{reply: func(m, p, b string) (int, string) {
				if i := strings.Index(p, "/statuses/"); m == "POST" && i >= 0 {
					field := func(k string) string {
						_, rest, _ := strings.Cut(b, `"`+k+`":"`)
						v, _, _ := strings.Cut(rest, `"`)
						return v
					}
					got = append(got, "status "+p[i+len("/statuses/"):]+" "+field("state")+" "+field("description"))
				}
				if i := strings.Index(p, "/git/commits/"); i >= 0 {
					var ps []string
					for _, s := range tc.parents[p[i+len("/git/commits/"):]] {
						ps = append(ps, fmt.Sprintf(`{"sha":%q}`, s))
					}
					return 200, `{"parents":[` + strings.Join(ps, ",") + `]}`
				}
				if m == "GET" && (strings.HasSuffix(p, "/reviews") || strings.HasSuffix(p, "/comments")) {
					return 200, "[]"
				}
				return 200, "{}"
			}})
			event := func(answer string) string {
				return `{"type":"item.completed","item":{"phase":"final_answer","text":"` + answer + `"}}`
			}
			late := "echo '" + event(tc.answer) + "'"
			if tc.answer == active {
				late = "echo 'thread already has an active turn' >&2; exit 1"
			}
			r.w.c.Codex = filepath.Join(r.w.c.Dir, "codex")
			started := filepath.Join(r.w.c.Dir, "started")
			os.WriteFile(r.w.c.Codex, []byte("#!/bin/bash\ncat >/dev/null\nif [ \"$2\" = resume ]; then "+late+"; exit; fi\ntouch '"+started+"'\necho '{\"type\":\"thread.started\",\"thread_id\":\"new\"}'\necho '"+event("VERDICT: PASS")+"'\n"), 0o755)
			r.w.c.ReviewTimeout, r.w.c.ReviewRetry, r.w.c.OneReview = 20*time.Second, 20*time.Second, tc.oneReview
			writeFile(r.w.c.cutFile(7), fmt.Sprintf("%s 1 old %d\n", reviewed, now.Add(-tc.started).Unix()))
			r.log = func(s string) { got = append(got, s) }
			r.review = func(a Review) (ReviewResult, bool) { return r.vendor.runReview(r, a, func() bool { return true }) }
			r.catchUp = func(a CatchUp) (CatchUpResult, bool) {
				got = append(got, "tests of "+a.PR.SHA+" passed at "+a.Passed)
				return CatchUpResult{Failed: true}, true
			}
			pr := feat
			pr.SHA = tc.head
			r.w.mu.Lock()
			defer r.w.mu.Unlock()
			r.run([]Action{Review{pr, "TES-1", 1}})
			all := strings.Join(got, "\n")
			for _, w := range tc.want {
				if !strings.Contains(all, w) {
					t.Errorf("missing %q in:\n%s", w, all)
				}
			}
			if _, err := os.Stat(started); (err == nil) != tc.fresh {
				t.Errorf("new review started: %v, want %v\n%s", err == nil, tc.fresh, all)
			}
			if _, err := os.Stat(r.w.c.cutFile(7)); (err == nil) != (tc.answer == active && !tc.fresh) {
				t.Errorf("cut file kept: %v\n%s", err == nil, all)
			}
		})
	}
}
