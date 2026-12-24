package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

var fileLink = regexp.MustCompile(`\[([^\]]*)\]\(file://[^)]*\)`)

const waitingForCodex = "Waiting for Codex: its limit is used up"

func isReview(body string) bool {
	return strings.HasPrefix(body, "**Codex review**") || strings.HasPrefix(body, "**Gemini review**")
}

func (r ReviewResult) by() string {
	if r.By == "" {
		return "Codex"
	}
	return r.By
}

func pickReviewer(c Config, head string, codexOut func() bool) string {
	gemini := !strings.HasPrefix(head, "gemini/")
	switch {
	case c.Reviewer == "gemini" && gemini:
		return "Gemini"
	case c.Backup == "" || !codexOut():
		return "Codex"
	case gemini:
		return "Gemini"
	}
	return ""
}

func limitReached(line []byte) (reached, answered bool) {
	type window struct{ UsedPercent float64 }
	var m struct {
		ID     *int
		Result struct {
			RateLimits struct {
				Primary, Secondary   *window
				RateLimitReachedType *string
			}
		}
	}
	if json.Unmarshal(line, &m) != nil || m.ID == nil || *m.ID != 1 {
		return false, false
	}
	l := m.Result.RateLimits
	full := func(w *window) bool { return w != nil && w.UsedPercent >= 100 }
	return full(l.Primary) || full(l.Secondary) || l.RateLimitReachedType != nil, true
}

func (v Vendors) codexOut() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, v.w.c.Codex, "app-server")
	cmd.Env, cmd.WaitDelay = childEnv(v.w.c), 5*time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return false
	}
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return false
	}
	defer func() { cancel(); cmd.Wait() }()
	io.WriteString(in, `{"id":0,"method":"initialize","params":{"clientInfo":{"name":"factory-gate","version":"1"}}}`+"\n")
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 1<<16), 16<<20)
	for sc.Scan() {
		var m struct{ ID *int }
		if json.Unmarshal(sc.Bytes(), &m) == nil && m.ID != nil && *m.ID == 0 {
			io.WriteString(in, `{"method":"initialized"}`+"\n"+`{"id":1,"method":"account/rateLimits/read"}`+"\n")
		}
		if reached, ok := limitReached(sc.Bytes()); ok {
			return reached
		}
	}
	return false
}

func lockedDown(home, dir string) string {
	b, _ := json.Marshal(map[string]any{
		"enableTerminalSandbox": true,
		"toolPermission":        "proceed-in-sandbox",
		"permissions": map[string][]string{
			"allow": {"read_file(" + dir + ")", "write_file(" + dir + ")"},
			"deny":  {"read_file(" + home + ")", "write_file(" + home + ")", "read_url(*)", "mcp(*)"},
		},
	})
	return string(b)
}

func (v Vendors) geminiReview(a Review, prompt string, limit time.Duration) (thread, answer string, cutOff bool) {
	c := v.w.c
	errPath := c.runs(fmt.Sprintf("%s-pr%d-gemini-review.err", c.Name, a.PR.N))
	dir, err := os.MkdirTemp("", fmt.Sprintf("gate-%s-review%d-", c.Name, a.PR.N))
	if err == nil {
		defer os.RemoveAll(dir)
		dir, err = filepath.EvalSymlinks(dir)
	}
	if err != nil {
		writeFile(errPath, err.Error()+"\n")
		return "", "", false
	}
	repo, env, err := cleanCopy(c, v.w.origin, v.w.gh.token(), dir, a.PR.SHA)
	tmp := filepath.Join(dir, "tmp")
	if err == nil {
		err = os.MkdirAll(tmp, 0o755)
	}
	if err == nil {
		co := exec.Command("git", "-C", repo, "checkout", "-q", "--detach", a.PR.SHA)
		co.Env = append(env, "GIT_CONFIG_NOSYSTEM=1")
		err = co.Run()
	}
	if err != nil {
		writeFile(errPath, err.Error()+"\n")
		return "", "", false
	}
	if c.Check != "" {
		v.w.testing.Lock()
		res := runCheck(c, repo, env, c.runs(fmt.Sprintf("%s-pr%d-%s.review-tests", c.Name, a.PR.N, short(a.PR.SHA))))
		v.w.testing.Unlock()
		prompt += "\n\n" + checkNote(c, res)
	}
	var stderr strings.Builder
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Agy, "--no-server", "--settings", lockedDown(os.Getenv("HOME"), dir), "--model", c.GeminiModel, "--output-format", "json", "-p", prompt)
	cmd.Dir, cmd.Env, cmd.Stderr, cmd.WaitDelay = repo, append(cleanEnv(), "TMPDIR="+tmp), &stderr, 10*time.Second
	cmd.Cancel = func() error {
		for _, pid := range descendants(cmd.Process.Pid) {
			syscall.Kill(pid, syscall.SIGKILL)
		}
		return cmd.Process.Kill()
	}
	out, err := cmd.Output()
	var res struct {
		ConversationID string `json:"conversation_id"`
		Status         string
		Response       string
	}
	if json.Unmarshal(out, &res) != nil || res.Status != "SUCCESS" || res.Response == "" {
		writeFile(errPath, fmt.Sprintf("%v\n%s\n%s\n", err, stderr.String(), out))
		return res.ConversationID, "", ctx.Err() != nil
	}
	return res.ConversationID, strings.TrimRight(fileLink.ReplaceAllString(res.Response, "$1"), " \n"), false
}

func checkNote(c Config, r CatchUpResult) string {
	result := "It passed."
	switch {
	case r.Failed:
		result = "It failed. The end of its output:\n" + r.Output
	case r.Review != "":
		result = "It did not finish: " + r.Review + "."
	}
	return fmt.Sprintf("The gate already ran the full check `%s` on this commit, outside your sandbox. That counts as your test run, so don't run all of it again; run single tests as you need them. Your sandbox has no network and can't reach files outside this directory. %s", c.Check, result)
}
