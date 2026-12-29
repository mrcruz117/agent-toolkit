package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

type switchAPI struct {
	on      bool
	added   time.Time
	broken  bool
	sticks  bool
	removed int
	next    func(m, p, b string) (int, string)
}

func (s *switchAPI) reply(m, p, b string) (int, string) {
	switch path, _, _ := strings.Cut(p, "?"); {
	case path == "/repos/own/lab/issues":
		if s.broken {
			return 500, "{}"
		}
		if !s.on {
			return 200, "[]"
		}
		return 200, `[{"number":98},{"number":99,"pull_request":{}}]`
	case path == "/repos/own/lab/issues/99/events":
		return 200, fmt.Sprintf(`[{"event":"labeled","created_at":"2020-01-01T00:00:00Z","label":{"name":"hold-tests"}},{"event":"labeled","created_at":%q,"label":{"name":"hold-tests"}},{"event":"labeled","created_at":"2099-01-01T00:00:00Z","label":{"name":"parked"}}]`, s.added.UTC().Format(time.RFC3339))
	case m == "DELETE" && strings.HasSuffix(path, "/issues/99/labels/hold-tests"):
		s.removed++
		if s.sticks {
			return 500, "{}"
		}
		s.on = false
		return 200, "[]"
	}
	return s.next(m, p, b)
}

func TestHoldTests(t *testing.T) {
	for _, tc := range []struct {
		name   string
		atOnce int
		fixed  bool
		set    func(*switchAPI)
		first  []string
	}{
		{"passed its review", 4, false, nil, []string{"REVIEW"}},
		{"passed its review, one at a time", 1, false, nil, []string{"REVIEW"}},
		{"fixed", 4, true, nil, nil},
		{"fixed, one at a time", 1, true, nil, nil},
		{"59 minutes old", 4, true, func(s *switchAPI) { s.added = now.Add(-59 * time.Minute) }, nil},
		{"61 minutes old", 4, true, func(s *switchAPI) { s.added = now.Add(-61 * time.Minute) }, []string{"TESTS"}},
		{"61 minutes old, label stays", 4, true, func(s *switchAPI) { s.added, s.sticks = now.Add(-61*time.Minute), true }, []string{"TESTS"}},
		{"unreadable", 4, true, func(s *switchAPI) { s.broken = true }, []string{"TESTS"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &lab{t: t, dir: t.TempDir(), statuses: map[string][]map[string]any{}}
			l.git("init", "-q", "-b", "dev")
			l.git("commit", "-q", "--allow-empty", "-m", "start")
			l.git("checkout", "-q", "-b", "pr")
			l.commit("pr", "pr.txt", "mine\n")
			l.pushed(0, "own")
			if tc.fixed {
				l.verdict(10, "failure", "FAIL", "x\n\nVERDICT: FAIL")
				l.fix(20)
				l.label(30)
			}
			s := &switchAPI{on: true, added: now.Add(-time.Minute), next: l.reply}
			if tc.set != nil {
				tc.set(s)
			}
			r, _ := testRunner(t, &fakeAPI{reply: s.reply})
			c := &r.w.c
			c.Tracker, c.ReviewsAtOnce, c.CatchUp, c.OneReview, c.Check = "github", tc.atOnce, true, true, "true"
			var did, logs []string
			r.log = func(line string) { logs = append(logs, line) }
			r.review = func(a Review) (ReviewResult, bool) {
				did = append(did, "REVIEW")
				l.reviews = append(l.reviews, map[string]any{"body": "**Codex review**\n\nVERDICT: PASS", "submitted_at": at(10), "user": map[string]string{"login": "[bot]"}})
				return ReviewResult{Answer: "VERDICT: PASS"}, true
			}
			r.catchUp = func(a CatchUp) (CatchUpResult, bool) {
				did = append(did, "TESTS")
				return CatchUpResult{}, true
			}
			pass := func() {
				runPRs(r, []PR{{N: 8, SHA: l.head, Base: "dev", Head: "pr", Body: "Ticket: #1", Labels: slices.Clone(l.labels)}}, func() bool { return true })
			}
			pass()
			if !slices.Equal(did, tc.first) {
				t.Fatalf("did %v\n%s", did, strings.Join(logs, "\n"))
			}
			tested := slices.Contains(tc.first, "TESTS")
			if tested != (l.merged != "") {
				t.Errorf("merged %q\n%s", l.merged, strings.Join(logs, "\n"))
			}
			if over := strings.HasPrefix(tc.name, "61"); over != (s.removed > 0) {
				t.Errorf("label taken off %d times", s.removed)
			}
			if tested {
				return
			}
			s.on, r.w.holding = false, false
			pass()
			if did[len(did)-1] != "TESTS" || l.merged == "" {
				t.Errorf("after the hold: did %v, merged %q\n%s", did, l.merged, strings.Join(logs, "\n"))
			}
		})
	}
}

func TestHoldInTheMiddleOfAPass(t *testing.T) {
	old := relistEvery
	relistEvery = 50 * time.Millisecond
	defer func() { relistEvery = old }()
	merged := map[string]bool{}
	s := &switchAPI{added: now, next: func(m, p, b string) (int, string) {
		switch {
		case strings.HasSuffix(p, "/merge"):
			merged[strings.Split(p, "/")[5]] = true
		case m == "GET" && strings.HasSuffix(p, "/statuses"):
			if strings.Contains(p, "/3/") {
				return 200, "[]"
			}
			return 200, `[{"state":"success","description":"PASS","context":"codex-review","creator":{"login":"[bot]"}}]`
		case strings.Contains(p, "/git/commits/"):
			return 200, `{"parents":[{"sha":"x"}]}`
		case strings.Contains(p, "/compare/"):
			return 200, `{"behind_by":0,"merge_base_commit":{"sha":"base1"}}`
		case m == "GET" && (strings.HasSuffix(p, "/files") || strings.HasSuffix(p, "/comments") || strings.HasSuffix(p, "/reviews") || strings.HasSuffix(p, "/pulls")):
			return 200, "[]"
		case strings.HasPrefix(p, "/repos/own/lab/issues/"):
			return 200, `{"number":1,"title":"t","body":"b"}`
		}
		return 200, "{}"
	}}
	r, _ := testRunner(t, &fakeAPI{reply: s.reply})
	c := &r.w.c
	c.Tracker, c.ReviewsAtOnce, c.CatchUp, c.OneReview, c.Check = "github", 2, true, true, "true"
	var logs []string
	r.log = func(line string) { logs = append(logs, line) }
	var tests []int
	during := 0
	r.catchUp = func(a CatchUp) (CatchUpResult, bool) {
		tests = append(tests, a.PR.N)
		s.on = len(tests) == 1
		return CatchUpResult{}, true
	}
	r.review = func(a Review) (ReviewResult, bool) {
		for !r.w.holding {
			r.w.mu.Unlock()
			time.Sleep(5 * time.Millisecond)
			r.w.mu.Lock()
		}
		r.w.mu.Unlock()
		time.Sleep(200 * time.Millisecond)
		r.w.mu.Lock()
		during = len(tests)
		s.on = false
		r.w.mu.Unlock()
		time.Sleep(200 * time.Millisecond)
		r.w.mu.Lock()
		return ReviewResult{Answer: "VERDICT: FAIL"}, true
	}
	list := func() ([]PR, error) {
		var prs []PR
		for n := 1; n <= 3; n++ {
			if !merged[fmt.Sprint(n)] {
				prs = append(prs, PR{N: n, SHA: fmt.Sprint(n), Base: "dev", Head: fmt.Sprintf("b%d", n), Body: "Ticket: #1"})
			}
		}
		return prs, nil
	}
	writeFile(c.bumpedFile(1), "1 1\n")
	writeFile(c.bumpedFile(2), "2 1\n")
	r.relist = list
	prs, _ := list()
	done := make(chan bool)
	go func() { runPRs(r, prs, func() bool { return true }); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the pass does not end")
	}
	if during != 1 || len(tests) != 2 || !merged["1"] || !merged["2"] {
		t.Errorf("%d tests during the hold, %v in all, merged %v\n%s", during, tests, merged, strings.Join(logs, "\n"))
	}
}

func TestHoldEndsAnIdlePass(t *testing.T) {
	s := &switchAPI{on: true, added: now, next: func(m, p, b string) (int, string) { return 200, "[]" }}
	r, _ := testRunner(t, &fakeAPI{reply: s.reply})
	c := &r.w.c
	c.ReviewsAtOnce, c.CatchUp, c.OneReview, c.Check = 4, true, true, "true"
	writeFile(c.bumpedFile(1), "1 1\n")
	prs := []PR{{N: 1, SHA: "1", Base: "dev", Head: "b1"}}
	r.relist = func() ([]PR, error) { return prs, nil }
	done := make(chan bool)
	go func() { runPRs(r, slices.Clone(prs), func() bool { return true }); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("a pass with nothing but held tests goes on, so no new review can start after 40 minutes")
	}
}
