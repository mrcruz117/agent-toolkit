package main

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOneAtATime(t *testing.T) {
	var mu sync.Mutex
	dev, wrong := 0, 0
	base, head, parent := map[string]int{}, map[string]string{}, map[string]string{}
	status := map[string]string{}
	tested, merged := map[string]int{}, []string{}
	reviewed := map[string]bool{}
	behindAtTest := map[string]int{}
	f := &fakeAPI{reply: func(m, p, b string) (int, string) {
		mu.Lock()
		defer mu.Unlock()
		parts := strings.Split(p, "/")
		n := ""
		if len(parts) > 5 {
			n = parts[5]
		}
		last := parts[len(parts)-1]
		switch {
		case strings.HasSuffix(p, "/merge"):
			sha := head[n]
			if tested[sha] == 0 || behindAtTest[sha] != dev || base[sha] != dev {
				wrong++
			}
			dev++
			merged = append(merged, n)
		case strings.HasSuffix(p, "/update-branch"):
			old := head[n]
			head[n] += "a"
			parent[head[n]], base[head[n]] = old, dev
		case strings.Contains(p, "/compare/"):
			return 200, fmt.Sprintf(`{"behind_by":%d,"merge_base_commit":{"sha":"base1"}}`, dev-base[p[strings.LastIndex(p, ".")+1:]])
		case strings.Contains(p, "/git/commits/"):
			if parent[last] == "" {
				return 200, `{"parents":[{"sha":"x"}]}`
			}
			return 200, fmt.Sprintf(`{"parents":[{"sha":%q},{"sha":"dev"}]}`, parent[last])
		case m == "POST" && strings.Contains(p, "/statuses/"):
			if strings.Contains(b, `"success"`) {
				status[last] = "tests"
				if !strings.Contains(b, "tests only") {
					status[last] = "review"
				}
			}
		case strings.HasSuffix(p, "/statuses"):
			if status[parts[5]] != "" {
				return 200, `[{"state":"success","description":"PASS","context":"codex-review","creator":{"login":"[bot]"}}]`
			}
			return 200, "[]"
		case strings.HasSuffix(p, "/events"):
			return 200, `[{"event":"labeled","created_at":"2026-01-01T00:03:00Z","label":{"name":"fixed"}}]`
		case strings.HasSuffix(p, "/activity"):
			return 200, `[{"timestamp":"2026-01-01T00:02:00Z","after":"x","actor":{"login":"own"}}]`
		case m == "GET" && strings.HasSuffix(p, "/reviews"):
			if n < "6" || reviewed[n] {
				return 200, `[{"body":"**Codex review**\n\nVERDICT: FAIL","submitted_at":"2026-01-01T00:01:00Z","user":{"login":"[bot]"}}]`
			}
			return 200, "[]"
		case m == "GET" && (strings.HasSuffix(p, "/files") || strings.HasSuffix(p, "/comments") || strings.HasSuffix(p, "/pulls")):
			return 200, "[]"
		case m == "GET" && len(parts) == 6 && parts[4] == "pulls":
			return 200, fmt.Sprintf(`{"head":{"sha":%q,"ref":"b"},"labels":[{"name":"fixed"}]}`, head[n])
		case strings.HasPrefix(p, "/repos/own/lab/issues/"):
			return 200, `{"number":1,"title":"t","body":"b"}`
		}
		return 200, "{}"
	}}
	r, _ := testRunner(t, f)
	c := &r.w.c
	c.Tracker, c.ReviewsAtOnce, c.CatchUp, c.OneReview, c.Check = "github", 4, true, true, "true"
	var logs []string
	r.log = func(s string) { logs = append(logs, s) }
	testing, reviewing, most, runs := 0, 0, 0, 0
	var testLock sync.Mutex
	start := time.Now()
	var firstReview, lastTested time.Duration
	r.catchUp = func(a CatchUp) (CatchUpResult, bool) {
		r.w.mu.Unlock()
		testLock.Lock()
		mu.Lock()
		behindAtTest[a.PR.SHA] = base[a.PR.SHA]
		mu.Unlock()
		testing++
		if testing > 1 {
			t.Error("two test runs at once")
		}
		time.Sleep(100 * time.Millisecond)
		testing--
		runs++
		testLock.Unlock()
		r.w.mu.Lock()
		mu.Lock()
		tested[a.PR.SHA]++
		mu.Unlock()
		lastTested = time.Since(start)
		return CatchUpResult{}, true
	}
	r.review = func(a Review) (ReviewResult, bool) {
		if reviewing++; firstReview == 0 {
			firstReview = time.Since(start)
		}
		most = max(most, reviewing)
		r.w.mu.Unlock()
		time.Sleep(time.Duration(200+a.PR.N*10) * time.Millisecond)
		r.w.mu.Lock()
		reviewing--
		mu.Lock()
		reviewed[fmt.Sprint(a.PR.N)] = true
		mu.Unlock()
		v := "VERDICT: FAIL"
		if a.PR.N%2 == 0 {
			v = "VERDICT: PASS"
		}
		return ReviewResult{Answer: v}, true
	}
	var prs []PR
	for n := 1; n <= 9; n++ {
		pr := PR{N: n, SHA: fmt.Sprintf("%d", n), Base: "dev", Head: fmt.Sprintf("b%d", n), Body: "Ticket: #1", Labels: []string{"next"}}
		if n < 6 {
			pr.Labels = []string{"fixed"}
		}
		head[fmt.Sprint(n)] = pr.SHA
		prs = append(prs, pr)
	}
	runPRs(r, prs, func() bool { return true })
	all := strings.Join(logs, "\n")
	t.Logf("%d test runs, %d merges %v, first review after %v, at most %d reviews at once, last test after %v", runs, len(merged), merged, firstReview.Round(time.Millisecond), most, lastTested.Round(time.Millisecond))
	slices.Sort(merged)
	if strings.Join(merged, "") != "1234568" || wrong > 0 {
		t.Errorf("merged %v, %d of them not tested on the current dev\n%s", merged, wrong, all)
	}
	if runs > 7 || most != 4 {
		t.Errorf("%d test runs, %d reviews at once\n%s", runs, most, all)
	}
}

func TestReviewPassIsTestedBeforeTheMerge(t *testing.T) {
	for _, tc := range []struct {
		name    string
		atOnce  int
		one     bool
		results []CatchUpResult
		merged  bool
		want    []string
		state   string
	}{
		{"passes", 4, true, []CatchUpResult{{}}, true, []string{"REVIEW", "TESTS"}, "success PASS: tests passed too, after the review"},
		{"passes, one at a time", 1, false, []CatchUpResult{{}}, true, []string{"REVIEW", "TESTS"}, "success PASS: tests passed too, after the review"},
		{"fails", 4, true, []CatchUpResult{{Failed: true, Output: "boom"}}, false, []string{"REVIEW", "TESTS"}, "failure FAIL"},
		{"hangs", 1, false, []CatchUpResult{{Review: "slow", Hung: true}}, false, []string{"REVIEW", "TESTS"}, "failure FAIL"},
		{"could not run, then passes", 4, true, []CatchUpResult{{Review: "no git"}, {}}, true, []string{"REVIEW", "TESTS", "TESTS"}, "success PASS: tests passed too, after the review"},
		{"could not run, one at a time", 1, false, []CatchUpResult{{Review: "no git"}, {}}, true, []string{"REVIEW", "TESTS", "TESTS"}, "success PASS: tests passed too, after the review"},
		{"could not run, dev moved, then passes", 4, true, []CatchUpResult{{Review: "no git"}, {}}, true, []string{"REVIEW", "TESTS", "TESTS"}, "success PASS: tests only, after a clean merge from dev on "},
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
			r, _ := testRunner(t, &fakeAPI{reply: l.reply})
			c := &r.w.c
			r.w.origin, c.Tracker, c.ReviewsAtOnce, c.CatchUp, c.OneReview, c.Check = l.dir, "github", tc.atOnce, true, tc.one, "true"
			c.ErrorRetry = 0
			var did []string
			r.log = func(string) {}
			r.review = func(a Review) (ReviewResult, bool) {
				did = append(did, "REVIEW")
				l.reviews = append(l.reviews, map[string]any{"body": "**Codex review**\n\nVERDICT: PASS", "submitted_at": "2026-01-01T00:10:00Z", "user": map[string]string{"login": "[bot]"}})
				return ReviewResult{Answer: "VERDICT: PASS"}, true
			}
			r.catchUp = func(a CatchUp) (CatchUpResult, bool) {
				if l.merged != "" {
					t.Error("merged before the tests")
				}
				res := tc.results[0]
				tc.results = tc.results[1:]
				did = append(did, "TESTS")
				return res, true
			}
			for n := len(tc.results); n > 0; n-- {
				pr := PR{N: 8, SHA: l.head, Base: "dev", Head: "pr", Body: "Ticket: #1"}
				runPRs(r, []PR{pr}, func() bool { return true })
				if n > 1 {
					if l.merged != "" {
						t.Error("merged though the tests could not run")
					}
					l.behind = strings.Contains(tc.name, "dev moved")
				}
			}
			st := l.statuses[l.head][0]
			if got := fmt.Sprint(st["state"], " ", st["description"]); !strings.HasPrefix(got, tc.state) || !slices.Equal(did, tc.want) || (l.merged != "") != tc.merged {
				t.Errorf("did %v, status %q, merged %q", did, got, l.merged)
			}
		})
	}
}
