package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const githubAPI = "https://api.github.com"

type tokenSource struct {
	c   Config
	tok string
	at  time.Time
}

func tokenFresh(at, now time.Time) bool { return now.Unix()-at.Unix() <= 3000 }

func (t *tokenSource) refresh() error {
	if t.tok != "" && tokenFresh(t.at, time.Now()) {
		return nil
	}
	key, err := readAppKey(filepath.Join(t.c.Dir, "gate-app.pem"))
	if err != nil {
		return err
	}
	jwt, err := appJWT(key, t.c.AppID, time.Now())
	if err != nil {
		return err
	}
	tok, err := installationToken(&http.Client{Timeout: 30 * time.Second}, githubAPI, t.c.Repo, jwt)
	if err != nil {
		return err
	}
	t.tok, t.at = tok, time.Now()
	return nil
}

func factoryDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	exe, _ = filepath.EvalSymlinks(exe)
	dir := filepath.Dir(exe)
	if _, err := os.Stat(filepath.Join(dir, "VERSION")); err == nil {
		return dir
	}
	return filepath.Dir(dir)
}

func main() { os.Exit(run()) }

func run() int {
	args := os.Args[1:]
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, ".factory")
	if len(args) == 1 && args[0] == "watchdog" {
		watchdog(dir)
		return 0
	}
	dry := len(args) == 2 && args[0] == "--dry-run"
	status := len(args) == 2 && args[0] == "status"
	if dry || status {
		args = args[1:]
	}
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: gate [--dry-run | status] <repo-name> | gate watchdog")
		return 2
	}
	name := args[0]
	lg := logger{filepath.Join(dir, "factory-"+name+".log"), time.Now}
	c, err := loadConfig(dir, factoryDir(), name)
	if err != nil {
		if strings.HasPrefix(err.Error(), "unknown tracker ") && !dry && !status {
			lg.line(err.Error())
		}
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if status {
		ts := &tokenSource{c: c}
		if err := ts.refresh(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		w := &World{c: c, gh: newGitHub(githubAPI, func() string { return ts.tok }), lin: newLinear("https://api.linear.app/graphql", c.LinearKey), now: time.Now}
		if err := showStatus(w); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	logf := lg.line
	var record []string
	if !dry {
		writeFile(heartbeatPath(dir, name), fmt.Sprintf("%d\n", time.Now().Unix()))
	}
	hung := ""
	progress := func() {}
	if dry {
		logf = func(s string) { record = append(record, "log "+s) }
	} else {
		l, ok, h := takeLock(filepath.Join(dir, "factory-"+name+".lock"), time.Now(), logf)
		if !ok {
			return 0
		}
		defer l.release()
		hung = h
		progress = func() {
			l.renew(time.Now())
			writeFile(donePath(dir, name), fmt.Sprintf("%d\n", time.Now().Unix()))
		}
		go keepBeating(heartbeatPath(dir, name), time.Minute)
	}
	alertsPath := filepath.Join(dir, "alerts-"+name+".json")
	prev, _ := os.ReadFile(alertsPath)
	alerts := newAlerts(prev)
	if hung != "" {
		alerts.surprise("a gate pass was stuck for over 90 minutes", fmt.Sprintf("Process %s finished nothing in that time and still held the lock, so a new pass took over. Check what it is stuck on.", hung))
	}
	ts := &tokenSource{c: c}
	refresh := func() bool {
		if err := ts.refresh(); err != nil {
			logf("token refresh failed")
			fmt.Fprintln(os.Stderr, time.Now().UTC().Format(time.RFC3339), "token refresh:", err)
			alerts.apiError("GitHub", "token refresh", err)
			return false
		}
		return true
	}
	lin := newLinear("https://api.linear.app/graphql", c.LinearKey)
	flush := func(gh *GitHub) {
		for _, d := range alerts.due(time.Now()) {
			if dry {
				record = append(record, "alert "+d[0]+": "+d[1])
				continue
			}
			if postAlert(c, lin, gh, d[0], d[1]) {
				alerts.sent(d[0], time.Now())
			}
		}
		if !dry {
			alerts.save(alertsPath)
		}
	}
	if !refresh() {
		flush(nil)
		return 1
	}
	w := &World{c: c, gh: newGitHub(githubAPI, func() string { return ts.tok }), lin: newLinear("https://api.linear.app/graphql", c.LinearKey), now: time.Now, alerts: alerts}
	w.gh.onErr = func(what string, err error) { alerts.apiError("GitHub", what, err) }
	w.lin.onErr = func(what string, err error) { alerts.apiError("Linear", what, err) }
	r := &Runner{w: w, log: logf, dry: dry, vendor: Vendors{w}, progress: progress, record: func(s string) { record = append(record, s) }}
	r.review = func(a Review) (ReviewResult, bool) { return r.vendor.runReview(r, a, refresh) }
	r.catchUp = func(a CatchUp) (CatchUpResult, bool) { return r.vendor.runCatchUp(r, a, refresh) }
	pass(r, refresh)
	flush(w.gh)
	if !dry {
		writeFile(donePath(dir, name), fmt.Sprintf("%d\n", time.Now().Unix()))
	}
	if dry {
		for _, s := range record {
			fmt.Println(s)
		}
	}
	return 0
}

func pass(r *Runner, refresh func() bool) {
	w, c := r.w, r.w.c
	w.mu.Lock()
	defer w.mu.Unlock()
	chores(r)
	prs, err := w.openPRs()
	if err != nil {
		fmt.Fprintln(os.Stderr, time.Now().UTC().Format(time.RFC3339), "open PRs:", err)
	}
	w.mu.Unlock()
	if c.ReviewsAtOnce > 1 && !r.dry {
		r.relist = w.openPRs
		r.chores = func() { chores(r) }
	}
	runPRs(r, prs, refresh)
	w.mu.Lock()
	r.run(decideArchive(c, w.archiveFacts()))
	r.run(decideGeminiWaiting(c, w.now(), w.geminiWaitingLast()))
}

func chores(r *Runner) {
	w, c := r.w, r.w.c
	if f, ok := w.upkeepFacts(); ok {
		r.run(decideUpkeep(c, f))
	}
	if f := w.reportFacts(); reportDue(c, w.now(), f) {
		w.reportQuery(&f)
		r.run(decideReportCheck(c, w.now(), f))
	}
	for _, t := range w.candidates() {
		r.run(decidePickup(c, t, livePickup{w, t}.facts()))
	}
	var heads []string
	for _, b := range w.builds() {
		if heads == nil {
			heads = w.prHeads()
		}
		r.run(decideBuildWatch(c, w.now(), b, heads, liveBuild{w, b}))
	}
}

var (
	relistEvery = time.Minute
	choresEvery = 2 * time.Minute
	pollEvery   = time.Second
	reviewsFor  = 3 * time.Hour
	testsFor    = 3*time.Hour + 30*time.Minute
)

func runPRs(r *Runner, prs []PR, refresh func() bool) {
	w, c := r.w, r.w.c
	line := c.testLine() && !r.dry
	toReview := map[int]bool{}
	isTest := func(p PR) bool { return (c.bumped(p.N) || c.OneReview && p.fixed()) && !toReview[p.N] }
	rank := func(p PR) int {
		switch {
		case c.bumped(p.N):
			return 0
		case c.OneReview && p.fixed():
			return 1
		case p.next():
			return 2
		}
		return 3
	}
	byRank := func(a, b PR) int { return rank(a) - rank(b) }
	slices.SortStableFunc(prs, byRank)
	start, listed, chored := time.Now(), time.Now(), time.Now()
	handled, busy := map[int]string{}, map[int]bool{}
	handledAt := map[int]time.Time{}
	lookAgain := c.ErrorRetry + time.Minute
	key := func(p PR) string { return fmt.Sprint(p.N, p.SHA, p.Base, p.Labels) }
	take := func(tests bool) (PR, bool) {
		for {
			age := time.Since(start)
			if r.relist != nil && (age > testsFor || line && !tests && age > reviewsFor) {
				return PR{}, false
			}
			if r.chores != nil && time.Since(chored) >= choresEvery && refresh() {
				chored = time.Now()
				r.chores()
			}
			if r.relist != nil && time.Since(listed) >= relistEvery && refresh() {
				listed = time.Now()
				if fresh, err := r.relist(); err == nil {
					prs = slices.DeleteFunc(fresh, func(p PR) bool { return busy[p.N] || handled[p.N] == key(p) && time.Since(handledAt[p.N]) <= lookAgain })
					slices.SortStableFunc(prs, byRank)
				}
			}
			if r.relist != nil && age > reviewsFor {
				prs = slices.DeleteFunc(slices.Clone(prs), func(p PR) bool { return !isTest(p) })
			}
			i := slices.IndexFunc(prs, func(p PR) bool { return !line || isTest(p) == tests })
			if line && tests && i >= 0 && (w.holding && time.Since(w.holdRead) < relistEvery || w.testsHeld(r.log)) {
				i = -1
			}
			if i >= 0 {
				pr := prs[i]
				prs = slices.Delete(slices.Clone(prs), i, i+1)
				return pr, true
			}
			onlyHeld := w.holding && !slices.ContainsFunc(prs, func(p PR) bool { return !isTest(p) })
			if (len(prs) == 0 || onlyHeld) && len(busy) == 0 || !line && r.relist == nil {
				return PR{}, false
			}
			w.mu.Unlock()
			time.Sleep(pollEvery)
			w.mu.Lock()
		}
	}
	handle := func(pr PR, tests bool) (PR, bool) {
		handled[pr.N], handledAt[pr.N], busy[pr.N] = key(pr), time.Now(), true
		defer func() {
			delete(busy, pr.N)
			if r.progress != nil {
				r.progress()
			}
		}()
		if !refresh() {
			prs = nil
			return PR{}, false
		}
		lp := &livePR{w: w, pr: pr}
		if r.dry {
			st, _ := lp.Status()
			r.record(fmt.Sprintf("# #%d %s<-%s %s %q %s", pr.N, pr.Base, pr.Head, st.State, st.Desc, st.At.UTC().Format(time.RFC3339)))
		}
		own := *r
		own.updated, own.handOver, own.unlabeled, own.held = false, false, false, false
		own.line, own.tests, own.mustReview = line, tests, toReview[pr.N]
		if r.relist != nil {
			own.reviewsUntil = start.Add(reviewsFor)
		}
		again := !line && c.bumped(pr.N)
		if again {
			w.reviewAgain(pr.N, true)
		}
		if tests {
			w.testingPR = pr.N
		} else {
			delete(toReview, pr.N)
		}
		own.run(decidePR(c, w.now(), pr, lp))
		if tests {
			w.testingPR = 0
		}
		if again {
			w.reviewAgain(pr.N, false)
		}
		if own.handOver || own.unlabeled || own.held {
			delete(handled, pr.N)
		}
		if own.handOver {
			toReview[pr.N] = tests
			pr.Labels = slices.DeleteFunc(slices.Clone(pr.Labels), func(l string) bool { return l == "rereview" })
			return pr, true
		}
		if own.updated && (c.ReviewsAtOnce > 1 || c.OneReview && pr.fixed()) {
			if sha := w.headAfter(pr); sha != "" {
				pr.SHA = sha
				return pr, true
			}
		}
		if own.updated && pr.next() {
			prs = slices.DeleteFunc(slices.Clone(prs), func(p PR) bool { return rank(p) == 3 })
		}
		return PR{}, false
	}
	var wg sync.WaitGroup
	work := func(tests bool) {
		w.mu.Lock()
		defer w.mu.Unlock()
		for {
			pr, ok := take(tests)
			if !ok {
				return
			}
			again := true
			for again {
				pr, again = handle(pr, tests)
				if again && (!tests || !isTest(pr)) {
					prs = append([]PR{pr}, prs...)
					break
				}
			}
		}
	}
	for range max(1, c.ReviewsAtOnce) {
		wg.Go(func() { work(false) })
	}
	if line {
		wg.Go(func() { work(true) })
	}
	wg.Wait()
}

func postAlert(c Config, lin *Linear, gh *GitHub, cause, detail string) bool {
	body := alertBody(c.Name, cause, detail)
	if c.Tracker == "linear" && c.LinearTeam != "" {
		var out struct {
			Teams struct {
				Nodes []struct {
					Issues struct{ Nodes []struct{ ID string } }
				}
			}
		}
		err := lin.Query(`query($k: String!) { teams(filter: {key: {eq: $k}}) { nodes { issues(filter: {title: {eq: "usage"}}) { nodes { id } } } } }`, map[string]any{"k": c.LinearTeam}, &out)
		if err == nil && len(out.Teams.Nodes) > 0 && len(out.Teams.Nodes[0].Issues.Nodes) > 0 {
			var res struct{ CommentCreate struct{ Success bool } }
			if lin.Query(`mutation($i: CommentCreateInput!) { commentCreate(input: $i) { success } }`,
				map[string]any{"i": map[string]string{"issueId": out.Teams.Nodes[0].Issues.Nodes[0].ID, "body": body}}, &res) == nil && res.CommentCreate.Success {
				return true
			}
		}
	}
	if gh == nil {
		return false
	}
	return gh.Do("POST", "repos/"+c.Repo+"/issues", map[string]string{"title": "gate alert: " + cause, "body": body}, nil) == nil
}

func keepBeating(path string, every time.Duration) {
	for range time.Tick(every) {
		writeFile(path, fmt.Sprintf("%d\n", time.Now().Unix()))
	}
}
