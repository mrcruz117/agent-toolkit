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
	if cut := readCut(r.w.c.cutFile(7)); cut.Thread != "th" || time.Since(time.Unix(cut.Started, 0)) > time.Minute {
		t.Errorf("the cut review's conversation is not kept: %+v", cut)
	}
	writeFile(r.w.c.cutFile(7), sha+" 1\n")
	start := time.Now()
	r.run([]Action{Review{feat, "TES-1", 1}})
	if d := time.Since(start); d < 2*time.Second {
		t.Errorf("retry had only %v", d)
	}
	if _, ok := readStamped(r.w.c.cutFile(7)); ok || logs[len(logs)-1] != "#7 parked: review cut off twice" {
		t.Errorf("second cut-off:\n%s", strings.Join(logs, "\n"))
	}
	got := keys(afterReview(r.w.c, Review{feat, "TES-1", 1}, ReviewResult{Answer: "VERDICT: FAIL", Cuts: 1})...)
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
		{"behind", 1, "update 6, review 6, update 4, review 4, update 9, review 9, update 5, review 5"},
	} {
		var did []string
		f := &fakeAPI{reply: func(m, p, b string) (int, string) {
			switch {
			case m == "GET" && len(strings.Split(p, "/")) == 6 && strings.Contains(p, "/pulls/"):
				return 200, `{"head":{"sha":"new"}}`
			case strings.Contains(p, "/compare/") && strings.HasSuffix(p, "new"):
				return 200, `{"behind_by":0,"merge_base_commit":{"sha":"base1"}}`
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

func TestBumpedPRMergesFirst(t *testing.T) {
	for _, tc := range []struct {
		name, slow string
		merges     string
		reviews    map[int]int
	}{
		{"passes again", "VERDICT: PASS", "8, 9", map[int]int{8: 1, 9: 2}},
		{"fails", "VERDICT: FAIL", "9", map[int]int{8: 1, 9: 1}},
		{"cut off", "", "9", map[int]int{8: 1, 9: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			dev := 0
			base, head := map[string]int{"8a": 0, "9a": 0}, map[string]string{"8": "8a", "9": "9a"}
			var merges []string
			f := &fakeAPI{reply: func(m, p, b string) (int, string) {
				mu.Lock()
				defer mu.Unlock()
				parts := strings.Split(p, "/")
				switch {
				case strings.HasSuffix(p, "/merge"):
					dev++
					merges = append(merges, parts[5])
				case strings.HasSuffix(p, "/update-branch"):
					head[parts[5]] += "a"
					base[head[parts[5]]] = dev
				case strings.Contains(p, "/compare/"):
					sha := p[strings.LastIndex(p, ".")+1:]
					return 200, fmt.Sprintf(`{"behind_by":%d,"merge_base_commit":{"sha":"base1"}}`, dev-base[sha])
				case m == "GET" && (strings.HasSuffix(p, "/statuses") || strings.HasSuffix(p, "/files") || strings.HasSuffix(p, "/comments") || strings.HasSuffix(p, "/reviews") || strings.HasSuffix(p, "/pulls")):
					return 200, "[]"
				case m == "GET" && len(parts) == 6 && parts[4] == "pulls":
					return 200, fmt.Sprintf(`{"head":{"sha":%q,"ref":"b"}}`, head[parts[5]])
				case strings.HasPrefix(p, "/repos/own/lab/issues/"):
					return 200, `{"number":1,"title":"t","body":"b"}`
				}
				return 200, "{}"
			}}
			r, _ := testRunner(t, f)
			codex := filepath.Join(r.w.c.Dir, "codex")
			os.WriteFile(codex, []byte(`#!/bin/bash
in=$(cat)
v="VERDICT: PASS"
echo '{"type":"thread.started","thread_id":"th"}'
if [[ "$in" == *"--detach 8a"* ]]; then
  v="`+tc.slow+`"
  [ -n "$v" ] || exec sleep 30
  sleep 1
fi
echo '{"type":"item.completed","item":{"phase":"final_answer","text":"'"$v"'"}}'
`), 0o755)
			r.w.c.Codex, r.w.c.ReviewsAtOnce, r.w.c.Tracker = codex, 2, "github"
			r.w.c.ReviewTimeout, r.w.c.ReviewRetry = 2*time.Second, 2*time.Second
			writeFile(r.w.c.bumpedFile(8), "8 1\n")
			var logs []string
			r.log = func(s string) { logs = append(logs, s) }
			r.review = func(a Review) (ReviewResult, bool) {
				return r.vendor.runReview(r, a, func() bool { return true })
			}
			runPRs(r, []PR{
				{N: 9, SHA: "9a", Base: "dev", Head: "b9", Body: "Ticket: #1", Labels: []string{"next"}},
				{N: 8, SHA: "8a", Base: "dev", Head: "b8", Body: "Ticket: #1"},
			}, func() bool { return true })
			all := strings.Join(logs, "\n")
			if got := strings.Join(merges, ", "); got != tc.merges {
				t.Errorf("merged %s\n%s", got, all)
			}
			for n, want := range tc.reviews {
				if got := strings.Count(all, fmt.Sprintf("#%d review start", n)); got != want {
					t.Errorf("#%d reviewed %d times\n%s", n, got, all)
				}
			}
			if !strings.Contains(all, "#9 merge waits for #8") || r.w.c.bumped(8) || r.w.c.bumped(9) {
				t.Errorf("wait or stamp wrong\n%s", all)
			}
		})
	}
}

func TestFreeSlotsFill(t *testing.T) {
	oldEvery, oldReviews, oldTests := relistEvery, reviewsFor, testsFor
	relistEvery, reviewsFor, testsFor = 20*time.Millisecond, 2*time.Second, 3*time.Second
	defer func() { relistEvery, reviewsFor, testsFor = oldEvery, oldReviews, oldTests }()
	f := &fakeAPI{reply: func(m, p, b string) (int, string) {
		switch {
		case m == "GET" && (strings.HasSuffix(p, "/statuses") || strings.HasSuffix(p, "/files") || strings.HasSuffix(p, "/comments") || strings.HasSuffix(p, "/reviews")):
			return 200, "[]"
		case strings.Contains(p, "/compare/"):
			return 200, `{"behind_by":0,"merge_base_commit":{"sha":"base1"}}`
		case strings.HasPrefix(p, "/repos/own/lab/issues/"):
			return 200, `{"number":1,"title":"t","body":"b"}`
		}
		return 200, "{}"
	}}
	r, _ := testRunner(t, f)
	r.log = func(string) {}
	r.w.c.Tracker, r.w.c.ReviewsAtOnce = "github", 4
	pr := func(n int, sha string) PR { return PR{N: n, SHA: sha, Base: "dev", Head: "b", Body: "Ticket: #1"} }
	open := []PR{pr(1, "1a")}
	running, most := 0, 0
	var did []string
	r.relist = func() ([]PR, error) { return slices.Clone(open), nil }
	r.review = func(a Review) (ReviewResult, bool) {
		did = append(did, a.PR.SHA)
		running++
		most = max(most, running)
		if a.PR.SHA == "1a" {
			open = []PR{pr(1, "1b"), pr(2, "2a"), pr(3, "3a"), pr(4, "4a"), pr(5, "5a")}
		}
		r.w.mu.Unlock()
		time.Sleep(200 * time.Millisecond)
		r.w.mu.Lock()
		running--
		return ReviewResult{}, false
	}
	runPRs(r, slices.Clone(open), func() bool { return true })
	slices.Sort(did)
	if got := strings.Join(did, " "); got != "1a 1b 2a 3a 4a 5a" || most != 4 {
		t.Errorf("reviewed %s, at most %d at once", got, most)
	}
	did, reviewsFor = nil, -1
	writeFile(r.w.c.bumpedFile(3), "3a 1\n")
	var logs []string
	r.log = func(s string) { logs = append(logs, s) }
	runPRs(r, slices.Clone(open), func() bool { return true })
	if got := strings.Join(logs, "; "); len(did) > 0 || got != "#3 review waits for the next pass" {
		t.Errorf("after the time for reviews: started %v, %s", did, got)
	}
	logs, testsFor = nil, -1
	runPRs(r, slices.Clone(open), func() bool { return true })
	if len(did)+len(logs) > 0 {
		t.Errorf("after the time for tests: %v %v", did, logs)
	}
}

func TestFixedMergesAfterTheTimeForReviews(t *testing.T) {
	old := reviewsFor
	reviewsFor = -1
	defer func() { reviewsFor = old }()
	l := &lab{t: t, dir: t.TempDir(), statuses: map[string][]map[string]any{}}
	l.git("init", "-q", "-b", "dev")
	l.git("commit", "-q", "--allow-empty", "-m", "start")
	l.commit("dev", "dev.txt", "dev1\n")
	l.git("checkout", "-q", "-b", "pr")
	l.commit("pr", "pr.txt", "mine\n")
	l.pushed(0, "own")
	l.commit("dev", "dev.txt", "dev2\n")
	l.verdict(10, "failure", "FAIL", "VERDICT: FAIL")
	l.fix(20)
	l.label(30)
	l.behind = true
	r, _ := testRunner(t, &fakeAPI{reply: l.reply})
	c := &r.w.c
	r.w.origin, c.Tracker, c.ReviewsAtOnce, c.CatchUp, c.OneReview, c.Check = l.dir, "github", 4, true, true, "grep -q dev2 dev.txt"
	r.log = func(string) {}
	r.catchUp = func(a CatchUp) (CatchUpResult, bool) {
		return r.vendor.runCatchUp(r, a, func() bool { return true })
	}
	list := []PR{{N: 8, SHA: l.head, Base: "dev", Head: "pr", Body: "Ticket: #1", Labels: []string{"fixed"}}}
	r.relist = func() ([]PR, error) { return list, nil }
	runPRs(r, slices.Clone(list), func() bool { return true })
	if l.merged == "" {
		t.Error("not merged")
	}
}

func TestLabelPutBackInTheSamePass(t *testing.T) {
	for _, seen := range []bool{true, false} {
		oldEvery := relistEvery
		relistEvery = 20 * time.Millisecond
		l := &lab{t: t, dir: t.TempDir(), statuses: map[string][]map[string]any{}}
		l.git("init", "-q", "-b", "dev")
		l.git("commit", "-q", "--allow-empty", "-m", "start")
		l.git("checkout", "-q", "-b", "pr")
		l.commit("pr", "pr.txt", "mine\n")
		l.pushed(0, "own")
		l.label(5)
		l.verdict(10, "failure", "FAIL", "VERDICT: FAIL")
		other := l.git("rev-parse", "dev")
		r, _ := testRunner(t, &fakeAPI{reply: func(m, p, b string) (int, string) {
			if strings.HasSuffix(p, "/pulls/9/reviews") {
				return 200, "[]"
			}
			return l.reply(m, p, b)
		}})
		c := &r.w.c
		r.w.origin, c.Tracker, c.ReviewsAtOnce, c.CatchUp, c.OneReview, c.Check = l.dir, "github", 4, true, true, "true"
		var logs []string
		r.log = func(s string) { logs = append(logs, s) }
		r.catchUp = func(a CatchUp) (CatchUpResult, bool) {
			return r.vendor.runCatchUp(r, a, func() bool { return true })
		}
		r.review = func(a Review) (ReviewResult, bool) {
			r.w.mu.Unlock()
			time.Sleep(time.Second)
			r.w.mu.Lock()
			return ReviewResult{}, false
		}
		bare := 0
		r.relist = func() ([]PR, error) {
			if l.merged != "" {
				return nil, nil
			}
			if len(l.labels) == 0 {
				if bare++; bare > 3 || !seen {
					l.label(20)
				}
			}
			return []PR{{N: 8, SHA: l.head, Base: "dev", Head: "pr", Body: "Ticket: #1", Labels: slices.Clone(l.labels)}}, nil
		}
		first, _ := r.relist()
		runPRs(r, append(first, PR{N: 9, SHA: other, Base: "dev", Head: "b9", Body: "Ticket: #1"}), func() bool { return true })
		relistEvery = oldEvery
		if l.merged == "" {
			t.Errorf("label seen off %v: not merged\n%s", seen, strings.Join(logs, "\n"))
		}
	}
}

func TestAFreePlaceNeverWaitsForTheSlowestReview(t *testing.T) {
	oldEvery, oldChores := relistEvery, choresEvery
	relistEvery, choresEvery = 20*time.Millisecond, 50*time.Millisecond
	defer func() { relistEvery, choresEvery = oldEvery, oldChores }()
	f := &fakeAPI{reply: func(m, p, b string) (int, string) {
		switch {
		case m == "GET" && (strings.HasSuffix(p, "/statuses") || strings.HasSuffix(p, "/files") || strings.HasSuffix(p, "/comments") || strings.HasSuffix(p, "/reviews")):
			return 200, "[]"
		case strings.Contains(p, "/compare/"):
			return 200, `{"behind_by":0,"merge_base_commit":{"sha":"base1"}}`
		case strings.HasPrefix(p, "/repos/own/lab/issues/"):
			return 200, `{"number":1,"title":"t","body":"b"}`
		}
		return 200, "{}"
	}}
	r, _ := testRunner(t, f)
	r.log = func(string) {}
	r.w.c.Tracker, r.w.c.ReviewsAtOnce, r.w.c.ErrorRetry = "github", 2, 300*time.Millisecond-time.Minute
	pr := func(n int) PR { return PR{N: n, SHA: fmt.Sprint(n, "a"), Base: "dev", Head: "b", Body: "Ticket: #1"} }
	open := []PR{pr(1), pr(2)}
	r.relist = func() ([]PR, error) { return slices.Clone(open), nil }
	chores, finished := 0, 0
	r.chores = func() { chores++ }
	r.progress = func() { finished++ }
	slow, during := false, map[int]int{}
	r.review = func(a Review) (ReviewResult, bool) {
		if slow {
			during[a.PR.N]++
		}
		wait := 50 * time.Millisecond
		if a.PR.N == 1 {
			slow, wait = true, 1500*time.Millisecond
		}
		r.w.mu.Unlock()
		time.Sleep(wait)
		r.w.mu.Lock()
		if a.PR.N == 1 {
			slow, open = false, nil
		} else if len(open) == 2 {
			open = append(open, pr(3))
		}
		return ReviewResult{}, false
	}
	runPRs(r, slices.Clone(open), func() bool { return true })
	if during[2] < 2 || during[3] < 1 {
		t.Errorf("reviews beside the slow one: %v; want #2 looked at again and #3 started", during)
	}
	if chores < 3 || finished < 4 {
		t.Errorf("beside the slow review: %d chores, %d signs of progress", chores, finished)
	}
}
