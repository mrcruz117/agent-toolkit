package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

type Vendors struct{ w *World }

func childEnv(c Config, extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GH_TOKEN=") && !strings.HasPrefix(kv, "GH_REPO=") {
			env = append(env, kv)
		}
	}
	return append(append(env, "GH_REPO="+c.Repo), extra...)
}

func cleanEnv() []string {
	home, user := os.Getenv("HOME"), os.Getenv("USER")
	return []string{"HOME=" + home, "USER=" + user,
		"PATH=" + home + "/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin",
		"TERM=xterm-256color", "LANG=en_US.UTF-8"}
}

const tooManyRunning = "running environments"
const crowdedPause = 20 * time.Minute

func geminiHold(now time.Time, refusal []byte) (until int64, why string) {
	if !bytes.Contains(refusal, []byte("resource_exhausted")) {
		return 0, ""
	}
	if bytes.Contains(refusal, []byte(tooManyRunning)) {
		return now.Add(crowdedPause).Unix(), "too many cloud machines running"
	}
	return holdUntil(now), "daily cloud time used up"
}

func holdUntil(now time.Time) int64 {
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		la = time.FixedZone("PST", -8*3600)
	}
	d := now.In(la).AddDate(0, 0, 1)
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 5, 0, 0, la).Unix()
}

func (v Vendors) dispatch(r *Runner, d Dispatch) (string, bool) {
	c := v.w.c
	os.MkdirAll(filepath.Join(c.Dir, "runs"), 0o755)
	f := c.runs(fmt.Sprintf("%s-%s-%s-%s", c.Name, d.Ticket, d.Builder, time.Now().Format("20060102-150405")))
	os.WriteFile(f+".prompt", []byte(d.Prompt), 0o644)
	if d.Prompt == "" {
		r.log(fmt.Sprintf("%s %s: no prompt (ticket unreadable)", d.Ticket, d.What))
		return "", false
	}
	id := ""
	switch d.Builder {
	case "codex":
		id = v.codexStart(f)
	case "gemini":
		if !v.w.cloudHeld() {
			id = v.script(f, false, "agy-remote.sh", c.Repo, f+".prompt", f+".log")
		}
		if id == "" {
			b, _ := os.ReadFile(f + ".err")
			if until, why := geminiHold(time.Now(), b); until > 0 {
				writeFile(filepath.Join(c.Dir, "gemini-held-until"), fmt.Sprintf("%d\n", until))
				r.log("gemini: " + why + "; holding Gemini work until " + time.Unix(until, 0).Format("15:04 MST"))
			}
		}
		if id == "" && v.w.cloudHeld() && v.w.localFree() {
			id = v.script(f, true, "agy-local.sh", c.Repo, f+".prompt", f+".log")
		}
	}
	if id == "" {
		r.log(fmt.Sprintf("%s %s: %s dispatch failed, see %s.err", d.Ticket, d.What, d.Builder, f))
		last := v.w.lastErrLine(d.Ticket, d.Builder)
		v.w.alerts.surprise(d.Builder+" run could not start", fmt.Sprintf("%s %s: %s", d.Ticket, d.What, orNone(last)))
		v.w.alerts.outcome("dispatch", true, d.Ticket+" "+d.What)
		return "", false
	}
	v.w.alerts.outcome("dispatch", false, "")
	r.log(dispatchedLine(d, id, f))
	return id, true
}

func (v Vendors) script(f string, appendErr bool, name string, args ...string) string {
	c := v.w.c
	flag := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if appendErr {
		flag = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	}
	errf, err := os.OpenFile(f+".err", flag, 0o644)
	if err != nil {
		return ""
	}
	defer errf.Close()
	cmd := exec.Command(filepath.Join(c.Factory, "gate", name), args...)
	cmd.Env = childEnv(c, "GEMINI_MODEL="+c.GeminiModel, "TMUX_BIN="+c.TmuxBin)
	cmd.Stderr = errf
	out, _ := cmd.Output()
	return strings.TrimRight(string(out), "\n")
}

func (v Vendors) codexStart(f string) string {
	c := v.w.c
	in, _ := os.Open(f + ".prompt")
	defer in.Close()
	logf, _ := os.Create(f + ".log")
	errf, _ := os.Create(f + ".err")
	defer logf.Close()
	defer errf.Close()
	cmd := exec.Command(c.Codex, "exec", "--skip-git-repo-check", "--cloud", "--env", c.CodexEnv, "--json", "-")
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = childEnv(c), in, logf, errf
	if cmd.Start() != nil {
		return ""
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	for i := 0; i < 60; i++ {
		if b, _ := os.ReadFile(f + ".log"); bytes.Contains(b, []byte(`"turn.started"`)) {
			break
		}
		select {
		case <-done:
			i = 60
		case <-time.After(time.Second):
		}
	}
	cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		cmd.Process.Kill()
		<-done
	}
	b, _ := os.ReadFile(f + ".log")
	id, _ := codexEvents(b)
	return id
}

func codexEvents(b []byte) (thread, answer string) {
	thread, answer, _ = codexOutput(b)
	return thread, answer
}

func codexOutput(b []byte) (thread, answer string, odd int) {
	var events []struct {
		Type     string
		ThreadID string `json:"thread_id"`
		Item     struct{ Phase, Text string }
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var e struct {
			Type     string
			ThreadID string `json:"thread_id"`
			Item     struct{ Phase, Text string }
		}
		if json.Unmarshal(line, &e) != nil {
			odd++
			continue
		}
		events = append(events, e)
	}
	for _, e := range events {
		if e.Type == "thread.started" && thread == "" {
			thread = e.ThreadID
		}
		if e.Type == "item.completed" && e.Item.Phase == "final_answer" {
			answer = e.Item.Text
		}
	}
	return thread, strings.TrimRight(answer, "\n"), odd
}

func (v Vendors) runReview(r *Runner, a Review, refresh func() bool) (ReviewResult, bool) {
	c := v.w.c
	start := time.Now()
	limit := c.ReviewTimeout
	cut := readCut(c.cutFile(a.PR.N))
	if cut.N > 0 {
		limit = c.ReviewRetry
	}
	if res, found, ok := v.lateReview(a, cut, refresh); !ok || found {
		return res, ok
	}
	r.run([]Action{
		SetStatus{a.PR.SHA, "pending", "Codex is reviewing"},
		Log{fmt.Sprintf("#%d review start round %d %s ticket %s", a.PR.N, a.Round, short(a.PR.SHA), a.Ticket)},
	})
	prompt := v.reviewPrompt(a)
	v.w.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), limit-time.Since(start))
	cmd := exec.CommandContext(ctx, c.Codex, "exec", "--skip-git-repo-check", "--cloud", "--env", c.CodexEnv, "--json", "-")
	cmd.Env, cmd.Stdin, cmd.WaitDelay = childEnv(c), strings.NewReader(prompt), 10*time.Second
	out, _ := cmd.Output()
	cancel()
	thread, answer, odd := codexOutput(out)
	if answer == "" && thread != "" {
		answer = v.recover(thread, start, limit)
	}
	cutOff := answer == "" && time.Since(start) >= limit
	v.w.mu.Lock()
	if odd > 0 {
		v.w.alerts.surprise("Codex sent output the gate could not read", fmt.Sprintf("Review of #%d: %d lines were not JSON.", a.PR.N, odd))
	}
	if !refresh() {
		return ReviewResult{}, false
	}
	return ReviewResult{Thread: thread, Answer: answer, Seconds: int64(time.Since(start) / time.Second), Skill: v.skillHash(), Cuts: cut.N, CutOff: cutOff, Started: start.Unix()}, true
}

type Cut struct {
	SHA, Thread string
	N           int
	Started     int64
}

func readCut(path string) Cut {
	b, _ := os.ReadFile(path)
	var cut Cut
	fmt.Sscan(string(b), &cut.SHA, &cut.N, &cut.Thread, &cut.Started)
	return cut
}

var lateLookup = 3 * time.Minute

func (v Vendors) lateReview(a Review, cut Cut, refresh func() bool) (res ReviewResult, found, ok bool) {
	c := v.w.c
	if cut.Thread == "" || cut.SHA != a.PR.SHA && (!c.CatchUp && !c.OneReview || !(&livePR{w: v.w, pr: a.PR}).onlyMergedSince(cut.SHA)) {
		return res, false, true
	}
	v.w.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), lateLookup)
	answer, running := v.resume(ctx, cut.Thread)
	running = running || ctx.Err() != nil
	cancel()
	v.w.mu.Lock()
	if !refresh() {
		return res, false, false
	}
	age := v.w.now().Unix() - cut.Started
	res = ReviewResult{Thread: cut.Thread, Answer: answer, Seconds: age, Skill: v.skillHash(), Cuts: cut.N, SHA: cut.SHA, Started: cut.Started}
	switch strings.TrimSpace(verdictOf(answer)) {
	case "VERDICT: PASS", "VERDICT: FAIL":
		return res, true, true
	}
	res.Running = running && age < int64(time.Hour/time.Second)
	return res, res.Running, true
}

func (v Vendors) resume(ctx context.Context, thread string) (answer string, running bool) {
	c := v.w.c
	cmd := exec.CommandContext(ctx, c.Codex, "exec", "resume", "--skip-git-repo-check", "--cloud", "--json", thread, "-")
	cmd.Env, cmd.WaitDelay = childEnv(c), 10*time.Second
	cmd.Stdin = strings.NewReader("The stream to this conversation dropped. Once your review is complete, output its final answer again, verbatim and complete, with nothing added. Run no commands.\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, _ := cmd.Output()
	os.WriteFile(c.runs(c.Name+"-recover.err"), stderr.Bytes(), 0o644)
	_, answer = codexEvents(out)
	return answer, bytes.Contains(stderr.Bytes(), []byte("already has an active turn"))
}

func (v Vendors) recover(thread string, start time.Time, limit time.Duration) string {
	for time.Since(start) < limit {
		ctx, cancel := context.WithTimeout(context.Background(), limit-time.Since(start))
		answer, running := v.resume(ctx, thread)
		cancel()
		if answer != "" || !running {
			return answer
		}
		time.Sleep(30 * time.Second)
	}
	return ""
}

func (v Vendors) reviewPrompt(a Review) string {
	c, w := v.w.c, v.w
	skill, _ := os.ReadFile(filepath.Join(c.Factory, "skills", "review", "SKILL.md"))
	var tickets, specs, seen []string
	for _, ref := range ticketRefs(c.Tracker, a.PR.Body) {
		tbody, _ := w.issueText(ref)
		tickets = append(tickets, tbody)
		if spec := refAfter(c.Tracker, "spec:", tbody); spec != "" && !slices.Contains(seen, spec) {
			seen = append(seen, spec)
			sbody, _ := w.issueText(spec)
			specs = append(specs, sbody)
		}
	}
	rs, _ := pages[ghReview](w.gh, fmt.Sprintf("repos/%s/pulls/%d/reviews?per_page=100", c.Repo, a.PR.N))
	var prior []ReviewNote
	for _, r := range rs {
		prior = append(prior, ReviewNote{r.User.Login, r.Body})
	}
	cs, _ := pages[ghComment](w.gh, fmt.Sprintf("repos/%s/issues/%d/comments?per_page=100", c.Repo, a.PR.N))
	var comments []ReviewNote
	for _, cm := range cs {
		comments = append(comments, ReviewNote{cm.User.Login, cm.Body})
	}
	return reviewPrompt(c, a.PR.SHA, skillBody(string(skill)), tickets, specs, priorRounds(c.Bot(), prior), prComments(c.Bot(), comments))
}

func (v Vendors) skillHash() string {
	c := v.w.c
	if b, err := os.ReadFile(filepath.Join(c.Factory, "VERSION")); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if h, ok := strings.CutPrefix(line, "skill="); ok {
				return h
			}
		}
	}
	out, _ := exec.Command("git", "-C", c.Factory, "log", "-1", "--format=%h", "--", "skills/review/SKILL.md").Output()
	h := strings.TrimSpace(string(out))
	if exec.Command("git", "-C", c.Factory, "diff", "--quiet", "--", "skills/review/SKILL.md").Run() != nil {
		h += "+dirty"
	}
	return h
}

func (v Vendors) startArchive() error {
	c := v.w.c
	cmd := exec.Command(c.TmuxBin, "-L", "factory-archive", "new-session", "-d", "-s", "archive", fmt.Sprintf("bash '%s'", filepath.Join(c.Factory, "gate", "archive.sh")))
	cmd.Env = cleanEnv()
	return cmd.Run()
}

func (v Vendors) geminiWaiting() {
	c := v.w.c
	cmd := exec.Command(filepath.Join(c.Factory, "gate", "gemini-waiting.sh"), c.Name)
	cmd.Env = childEnv(c)
	cmd.Run()
}

func dispatchedLine(d Dispatch, id, f string) string {
	return fmt.Sprintf("%s %s: %s dispatched run=%s log=%s", d.Ticket, d.What, d.Builder, id, filepath.Base(f))
}
