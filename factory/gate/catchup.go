package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var (
	catchUpLimit = 15 * time.Minute
	fetchLimit   = 5 * time.Minute
	firstLimit   = 20 * time.Minute
)

type CatchUp struct {
	PR     PR
	Passed string
	Ticket string
	Round  int
	Fixed  bool
}

func (a CatchUp) Key() string {
	if a.Fixed {
		return fmt.Sprintf("tests on fixed #%d round %d %s labelled at %s", a.PR.N, a.Round, short(a.PR.SHA), short(a.Passed))
	}
	return fmt.Sprintf("catch-up #%d round %d %s passed at %s", a.PR.N, a.Round, short(a.PR.SHA), short(a.Passed))
}

const testsPassed = "PASS: tests"

func (a CatchUp) first() bool { return !a.Fixed && a.Passed == a.PR.SHA }

type CatchUpResult struct {
	Review  string
	Dirty   bool
	Hung    bool
	Failed  bool
	Output  string
	Seconds int64
	Notes   []string
}

func (p *livePR) PassedBefore() string {
	sha := p.pr.SHA
	for range 50 {
		switch passed, ok := (&livePR{w: p.w, pr: PR{SHA: sha}}).verdict(); {
		case !ok:
			return ""
		case passed:
			return sha
		}
		var cm struct{ Parents []struct{ SHA string } }
		if p.w.gh.Do("GET", fmt.Sprintf("repos/%s/git/commits/%s", p.w.c.Repo, sha), nil, &cm) != nil || len(cm.Parents) != 2 {
			return ""
		}
		sha = cm.Parents[0].SHA
	}
	return ""
}

func (p *livePR) onlyMergedSince(reviewed string) bool {
	sha := p.pr.SHA
	for range 50 {
		if sha == reviewed {
			return true
		}
		var cm struct{ Parents []struct{ SHA string } }
		if p.w.gh.Do("GET", fmt.Sprintf("repos/%s/git/commits/%s", p.w.c.Repo, sha), nil, &cm) != nil || len(cm.Parents) != 2 {
			return false
		}
		sha = cm.Parents[0].SHA
	}
	return false
}

func (p *livePR) verdict() (passed, ok bool) {
	if p.loadStatuses() != nil {
		return false, false
	}
	for _, s := range p.statuses {
		if s.Context != "codex-review" || s.Creator.Login != p.w.c.Bot() {
			continue
		}
		if s.State == "failure" || s.Description == "Re-review requested" {
			return false, false
		}
		if s.State == "success" {
			passed = strings.HasPrefix(s.Description, "PASS")
			return passed, passed
		}
	}
	return false, true
}

func (v Vendors) runCatchUp(r *Runner, a CatchUp, refresh func() bool) (CatchUpResult, bool) {
	c := v.w.c
	what, since := "after a merge from "+c.Integration, "passed"
	if a.Fixed {
		what, since = "on the fixed PR", "labelled "+fixedLabel
	}
	if a.first() {
		what = "before merging"
	}
	r.run([]Action{
		SetStatus{a.PR.SHA, "pending", "Running the tests " + what},
		Log{fmt.Sprintf("#%d catch-up start %s, %s at %s", a.PR.N, short(a.PR.SHA), since, short(a.Passed))},
	})
	token := v.w.gh.token()
	v.w.mu.Unlock()
	v.w.testing.Lock()
	start := time.Now()
	res := catchUp(c, v.w.origin, token, a)
	res.Seconds = int64(time.Since(start) / time.Second)
	v.w.testing.Unlock()
	v.w.mu.Lock()
	for _, note := range res.Notes {
		r.log(fmt.Sprintf("#%d %s", a.PR.N, note))
	}
	return res, refresh()
}

func catchUp(c Config, origin, token string, a CatchUp) CatchUpResult {
	dir := filepath.Join(c.Dir, "catchup", fmt.Sprintf("%s-pr%d", c.Name, a.PR.N))
	os.RemoveAll(dir)
	defer os.RemoveAll(dir)
	repo, home := filepath.Join(dir, "repo"), filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		return CatchUpResult{Review: err.Error()}
	}
	env := append(slices.DeleteFunc(cleanEnv(), func(kv string) bool { return strings.HasPrefix(kv, "HOME=") }), "HOME="+home)
	if origin == "" {
		origin = "https://github.com/" + c.Repo + ".git"
	}
	if err := fetchCopy(c, origin, repo, a.PR.SHA, append(slices.Clone(env), "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=http.https://github.com/.extraheader",
		"GIT_CONFIG_VALUE_0=Authorization: Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)))); err != nil {
		return CatchUpResult{Review: err.Error()}
	}
	git := func(args ...string) (string, error) {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(slices.Clone(env), "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	why, err := onlyCleanMerges(git, a.PR.SHA, a.Passed, "origin/"+c.Integration)
	if err != nil {
		return CatchUpResult{Review: err.Error()}
	}
	if why != "" {
		return CatchUpResult{Review: why, Dirty: true}
	}
	if _, err := git("checkout", "-q", "--detach", a.PR.SHA); err != nil {
		return CatchUpResult{Review: "checkout: " + err.Error()}
	}
	logPath := c.runs(fmt.Sprintf("%s-pr%d-%s.tests", c.Name, a.PR.N, short(a.PR.SHA)))
	if len(c.Keep) == 0 {
		return runCheck(c, repo, env, logPath)
	}
	kept, notes := startKeep(c, repo, env, time.Now())
	res := runCheck(c, repo, env, logPath)
	if res.Review == "" && !res.Failed {
		if err := kept.save(); err != nil {
			notes = append(notes, "nothing new kept: "+err.Error())
		}
	}
	res.Notes = notes
	return res
}

func fetchCopy(c Config, origin, repo, sha string, env []string) error {
	copyDir := filepath.Join(c.Dir, "catchup", c.Name+".git")
	limit := fetchLimit
	if exec.Command("git", "--git-dir="+copyDir, "rev-parse", "-q", "--verify", "refs/heads/"+c.Integration).Run() != nil {
		limit = firstLimit
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	run := func(args ...string) error {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Env, cmd.WaitDelay = env, 10*time.Second
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		out, err := cmd.CombinedOutput()
		if ctx.Err() != nil {
			return fmt.Errorf("the download did not finish in %s", limit)
		}
		if err != nil {
			return fmt.Errorf("the download failed: %s", lastLine(string(out), err))
		}
		return nil
	}
	old, _ := filepath.Glob(filepath.Join(copyDir, "objects", "pack", "tmp_*"))
	for _, f := range old {
		os.Remove(f)
	}
	if _, err := os.Stat(filepath.Join(copyDir, "HEAD")); err != nil {
		if err := run("init", "-q", "--bare", copyDir); err != nil {
			return err
		}
	}
	if err := run("--git-dir="+copyDir, "-c", "maintenance.autoDetach=false", "-c", "gc.autoDetach=false", "fetch", "-q", "--no-tags", origin, "+refs/heads/"+c.Integration+":refs/heads/"+c.Integration, "+"+sha+":refs/heads/gate-pr"); err != nil {
		return err
	}
	return run("clone", "-q", "--no-checkout", "--no-hardlinks", copyDir, repo)
}

func onlyCleanMerges(git func(...string) (string, error), sha, passed, integration string) (string, error) {
	broken := func(what string, err error) (string, error) {
		return "", fmt.Errorf("git %s on %s: %w", what, short(sha), err)
	}
	no := func(err error) bool {
		var exit *exec.ExitError
		return errors.As(err, &exit) && exit.ExitCode() == 1
	}
	for sha != passed {
		line, err := git("rev-list", "--parents", "-n", "1", sha)
		f := strings.Fields(line)
		if err != nil {
			return broken("rev-list", err)
		}
		if len(f) != 3 {
			return short(sha) + " is not a merge", nil
		}
		if _, err := git("merge-base", "--is-ancestor", f[2], integration); no(err) {
			return fmt.Sprintf("%s merges %s, which is not on %s", short(sha), short(f[2]), integration), nil
		} else if err != nil {
			return broken("merge-base", err)
		}
		want, err := git("merge-tree", "--write-tree", f[1], f[2])
		if no(err) {
			return short(sha) + " had conflicts", nil
		} else if err != nil {
			return broken("merge-tree", err)
		}
		if got, err := git("rev-parse", sha+"^{tree}"); err != nil {
			return broken("rev-parse", err)
		} else if got != want {
			return short(sha) + " differs from the merge git makes", nil
		}
		sha = f[1]
	}
	return "", nil
}

func runCheck(c Config, repo string, env []string, logPath string) CatchUpResult {
	os.MkdirAll(filepath.Dir(logPath), 0o755)
	logf, err := os.Create(logPath)
	if err != nil {
		return CatchUpResult{Review: err.Error()}
	}
	defer logf.Close()
	cmd := exec.Command("bash", "-c", c.Check)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = repo, env, logf, logf
	if err := cmd.Start(); err != nil {
		return CatchUpResult{Review: err.Error()}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err = <-done:
	case <-time.After(catchUpLimit):
		for _, pid := range append(descendants(cmd.Process.Pid), cmd.Process.Pid) {
			syscall.Kill(pid, syscall.SIGKILL)
		}
		<-done
		return CatchUpResult{Review: fmt.Sprintf("the tests did not finish in %s", catchUpLimit), Hung: true}
	}
	if err == nil {
		return CatchUpResult{}
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || !exit.Exited() || exit.ExitCode() > 125 {
		return CatchUpResult{Review: "the tests could not run: " + err.Error()}
	}
	out := readTrim(logPath)
	if len(out) > 6000 {
		out = "…" + strings.ToValidUTF8(out[len(out)-6000:], "")
	}
	return CatchUpResult{Failed: true, Output: out}
}

func descendants(pid int) []int {
	out, _ := exec.Command("pgrep", "-P", strconv.Itoa(pid)).Output()
	var all []int
	for _, s := range strings.Fields(string(out)) {
		if kid, err := strconv.Atoi(s); err == nil {
			all = append(append(all, descendants(kid)...), kid)
		}
	}
	return all
}

func lastLine(out string, err error) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if l := lines[len(lines)-1]; l != "" {
		return l
	}
	return err.Error()
}

func afterCatchUp(c Config, a CatchUp, r CatchUpResult) []Action {
	pr := a.PR
	stays := c.OneReview || a.first()
	if stays && r.Hung {
		r = CatchUpResult{Failed: true, Output: r.Review, Seconds: r.Seconds}
	}
	if stays && r.Review != "" {
		out := []Action{Log{fmt.Sprintf("#%d catch-up end %s %ds: %s", pr.N, short(pr.SHA), r.Seconds, r.Review)}}
		switch {
		case r.Dirty && a.Fixed:
			return append(out, cancelFixed(c, pr, Status{}, "the PR changed after it was added")...)
		case r.Dirty:
			return append(out, needFix(c, pr, Status{})...)
		}
		return append(out, SetStatus{pr.SHA, "error", "The tests could not run; trying again"})
	}
	if r.Review != "" {
		return []Action{
			Log{fmt.Sprintf("#%d catch-up end %s %ds needs a review: %s", pr.N, short(pr.SHA), r.Seconds, r.Review)},
			Review{pr, a.Ticket, a.Round},
		}
	}
	if !r.Failed {
		desc := fmt.Sprintf(testsPassed+" only, after a clean merge from %s on %s", c.Integration, short(a.Passed))
		if a.Fixed {
			desc = fmt.Sprintf(testsPassed+" only, labelled %s on %s", fixedLabel, short(a.Passed))
		}
		if a.first() {
			desc = testsPassed + " passed too, after the review"
		}
		return []Action{
			Log{fmt.Sprintf("#%d catch-up end %s %ds tests pass", pr.N, short(pr.SHA), r.Seconds)},
			Try{
				Do:   SetStatus{pr.SHA, "success", desc},
				Then: []Action{Land{pr, true, true}},
			},
		}
	}
	why := fmt.Sprintf("This PR passed review at `%s`. Since then only `%s` was merged in, without conflicts, so the gate ran `%s` on the combined code instead of a new review.", short(a.Passed), c.Integration, c.Check)
	if a.Fixed {
		why = fmt.Sprintf("This PR was labelled `%s` at `%s`, so the gate ran `%s` on it, combined with `%s`.", fixedLabel, short(a.Passed), c.Check, c.Integration)
	}
	if a.first() {
		why = fmt.Sprintf("This PR passed review, so the gate ran `%s` on it before merging.", c.Check)
	}
	if c.OneReview {
		why += fmt.Sprintf(" Fix it, push, and then add the label `%s` to run the tests again.", fixedLabel)
	}
	body := fmt.Sprintf("%s It failed:\n\n````\n%s\n````\n\nVERDICT: FAIL", why, r.Output)
	out := []Action{
		PostReview{pr.N, fmt.Sprintf("**Codex review** (round %d, tests only, commit `%s`)\n\n%s", a.Round, short(pr.SHA), body)},
		Log{fmt.Sprintf("#%d catch-up end %s %ds tests FAIL", pr.N, short(pr.SHA), r.Seconds)},
		SetStatus{pr.SHA, "failure", "FAIL"},
	}
	if a.Fixed {
		out = append(out, RemoveLabel{pr.N, fixedLabel})
	}
	if a.Round < c.MaxRounds {
		out = append(out, Redispatch{pr, fmt.Sprintf("It failed review round %d. Fix each finding, or dismiss it with proof in a PR comment. The review:\n%s", a.Round, body)})
	}
	return out
}
