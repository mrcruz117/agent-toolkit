package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const githubAPI = "https://api.github.com"

type tokenSource struct {
	c   Config
	tok string
	at  time.Time
}

func (t *tokenSource) refresh() error {
	if t.tok != "" && time.Since(t.at) <= 3000*time.Second {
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

func main() {
	args := os.Args[1:]
	dry := len(args) == 2 && args[0] == "--dry-run"
	if dry {
		args = args[1:]
	}
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: gate [--dry-run] <repo-name>")
		os.Exit(2)
	}
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, ".factory")
	name := args[0]
	lg := logger{filepath.Join(dir, "factory-"+name+".log"), time.Now}
	c, err := loadConfig(dir, factoryDir(), name)
	if err != nil {
		if c.Name == "" && err.Error() != "" {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	}
	logf := lg.line
	var record []string
	if dry {
		logf = func(s string) { record = append(record, "log "+s) }
	} else {
		l, ok := takeLock(filepath.Join(dir, "factory-"+name+".lock"), time.Now(), logf)
		if !ok {
			return
		}
		defer l.release()
	}
	ts := &tokenSource{c: c}
	refresh := func() bool {
		if err := ts.refresh(); err != nil {
			logf("token refresh failed")
			fmt.Fprintln(os.Stderr, err)
			return false
		}
		return true
	}
	if !refresh() {
		os.Exit(1)
	}
	w := &World{c: c, gh: newGitHub(githubAPI, func() string { return ts.tok }), lin: newLinear("https://api.linear.app/graphql", c.LinearKey), now: time.Now}
	r := &Runner{w: w, log: logf, dry: dry, vendor: Vendors{w}, record: func(s string) { record = append(record, s) }}
	r.review = func(a Review) (ReviewResult, bool) { return r.vendor.runReview(r, a, refresh) }
	pass(r, refresh)
	if dry {
		for _, s := range record {
			fmt.Println(s)
		}
	}
}

func pass(r *Runner, refresh func() bool) {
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
		r.run(decideBuildWatch(c, w.now(), b, heads))
	}
	prs, err := w.openPRs()
	if err != nil {
		fmt.Fprintln(os.Stderr, "open PRs:", err)
	}
	for _, pr := range prs {
		if !refresh() {
			break
		}
		lp := &livePR{w: w, pr: pr}
		if r.dry {
			st, _ := lp.Status()
			r.record(fmt.Sprintf("# #%d %s<-%s %s %q %s", pr.N, pr.Base, pr.Head, st.State, st.Desc, st.At.UTC().Format(time.RFC3339)))
		}
		r.run(decidePR(c, w.now(), pr, lp))
	}
	r.run(decideArchive(c, w.archiveFacts()))
	r.run(decideGeminiWaiting(c, w.now(), w.geminiWaitingLast()))
}
