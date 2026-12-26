package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeAPI struct {
	calls []string
	reply func(method, path, body string) (int, string)
}

func (f *fakeAPI) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		if r.URL.Path == "/graphql" && r.Header.Get("Authorization") == "lk" {
			var q struct{ Variables map[string]any }
			json.Unmarshal(b, &q)
			v, _ := json.Marshal(q.Variables)
			body = string(v)
		}
		f.calls = append(f.calls, r.Method+" "+r.URL.RequestURI()+" "+body)
		code, out := 200, "{}"
		if f.reply != nil {
			code, out = f.reply(r.Method, r.URL.Path, body)
		}
		w.WriteHeader(code)
		w.Write([]byte(out))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func testRunner(t *testing.T, f *fakeAPI) (*Runner, []string) {
	pollEvery = 5 * time.Millisecond
	srv := f.server(t)
	c := cfg
	c.Dir = t.TempDir()
	var logs []string
	w := &World{c: c, gh: newGitHub(srv.URL, func() string { return "t" }), lin: newLinear(srv.URL+"/graphql", "lk"), now: func() time.Time { return now }}
	r := &Runner{w: w, log: func(s string) { logs = append(logs, s) }, vendor: Vendors{w}}
	t.Cleanup(func() { _ = logs })
	return r, logs
}

func TestRunnerGitHub(t *testing.T) {
	f := &fakeAPI{reply: func(m, p, b string) (int, string) {
		if strings.HasSuffix(p, "/update-branch") {
			return 422, `{"message":"expected head sha didn’t match current head ref."}`
		}
		if strings.HasSuffix(p, "/pulls/7") {
			return 200, `{"mergeable":true}`
		}
		return 200, "{}"
	}}
	r, _ := testRunner(t, f)
	var logs []string
	r.log = func(s string) { logs = append(logs, s) }
	r.run([]Action{
		SetStatus{sha, "error", "Merge conflict"},
		Comment{7, "hi"},
		AddLabel{7, "parked"},
		RemoveLabel{7, "rereview"},
		decideFeature(cfg, now, feat, with(ready(), func(f *fakePR) { f.behind = 1 }))[0],
	})
	want := []string{
		`POST /repos/own/lab/statuses/` + sha + ` {"context":"codex-review","description":"Merge conflict","state":"error"}`,
		`POST /repos/own/lab/issues/7/comments {"body":"hi"}`,
		`POST /repos/own/lab/issues/7/labels {"labels":["parked"]}`,
		`DELETE /repos/own/lab/issues/7/labels/rereview `,
		`PUT /repos/own/lab/pulls/7/update-branch {"expected_head_sha":"` + sha + `"}`,
		`GET /repos/own/lab/pulls/7 `,
	}
	if strings.Join(f.calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls:\n%s", strings.Join(f.calls, "\n"))
	}
	if len(logs) != 1 || logs[0] != "#7 update from dev failed (1): gh: expected head sha didn’t match current head ref. (HTTP 422)" {
		t.Errorf("logs %q", logs)
	}
	if b, _ := os.ReadFile(r.w.c.triesFile(7)); string(b) != sha+" 1\n" {
		t.Errorf("tries %q", b)
	}
}

func TestRunnerVarsAndStop(t *testing.T) {
	f := &fakeAPI{reply: func(m, p, b string) (int, string) {
		if strings.Contains(b, `"title":"flaky"`) {
			return 200, `{"data":{"issueCreate":{"issue":{"identifier":"TES-9","url":"https://linear/TES-9"}}}}`
		}
		if strings.Contains(b, `"body":"r2`) {
			return 200, `{"errors":[{"message":"down"}]}`
		}
		return 200, `{"data":{"commentCreate":{"success":true}}}`
	}}
	r, _ := testRunner(t, f)
	var logs []string
	r.log = func(s string) { logs = append(logs, s) }
	c := r.w.c
	c.LinearTeam = "TES"
	team := &LinearTeam{"T", "L", "U"}
	u := &Issue{N: 5, Title: "upkeep", URL: "https://gh/5", NodeID: "N5"}
	r.run(decideUpkeep(c, UpkeepFacts{Up: u, Health: []Issue{{N: 6, Title: "flaky", URL: "https://gh/6"}}, Team: team,
		New: []IssueComment{{11, "https://gh/c11", "r1"}, {12, "https://gh/c12", "r2"}, {13, "https://gh/c13", "r3"}}}))
	wantLogs := []string{"upkeep: #6 moved to TES-9", "upkeep: comment 11 copied", "upkeep: comment 12 Linear copy failed"}
	if strings.Join(logs, "\n") != strings.Join(wantLogs, "\n") {
		t.Errorf("logs:\n%s", strings.Join(logs, "\n"))
	}
	if !strings.Contains(strings.Join(f.calls, "\n"), `POST /repos/own/lab/issues/6/comments {"body":"Moved to Linear: [TES-9](https://linear/TES-9)"}`) {
		t.Errorf("link comment missing:\n%s", strings.Join(f.calls, "\n"))
	}
	if b, _ := os.ReadFile(c.upkeepSeen()); string(b) != "11\n" {
		t.Errorf("seen %q", b)
	}
	for _, call := range f.calls {
		if strings.Contains(call, "r3") || strings.Contains(call, "POST /repos/own/lab/issues ") {
			t.Errorf("ran past stop: %s", call)
		}
	}
}

func TestRunnerFiles(t *testing.T) {
	r, _ := testRunner(t, &fakeAPI{})
	r.vars = map[string]string{"run": "run7"}
	p := filepath.Join(r.w.c.Dir, "runs", "x")
	r.run([]Action{Stamp{p, sha}, RecordBuild{p + "b"}, Touch{p + "t"}})
	if b, _ := os.ReadFile(p); string(b) != sha+" 2000000000\n" {
		t.Errorf("stamp %q", b)
	}
	if b, _ := os.ReadFile(p + "b"); string(b) != "2000000000 run7\n" {
		t.Errorf("build %q", b)
	}
	if _, err := os.Stat(p + "t"); err != nil {
		t.Error(err)
	}
}

func TestCodexEvents(t *testing.T) {
	b := []byte(`{"type":"thread.started","thread_id":"th1"}
{"type":"turn.started"}
{"type":"item.completed","item":{"phase":"commentary","text":"x"}}
{"type":"item.completed","item":{"phase":"final_answer","text":"first"}}
{"type":"item.completed","item":{"phase":"final_answer","text":"Done.\nVERDICT: PASS\n"}}
`)
	if th, a := codexEvents(b); th != "th1" || a != "Done.\nVERDICT: PASS" {
		t.Errorf("%q %q", th, a)
	}
}

func TestHoldUntil(t *testing.T) {
	at := time.Date(2026, 12, 20, 23, 0, 0, 0, time.UTC)
	if got := time.Unix(holdUntil(at), 0).UTC(); !got.Equal(time.Date(2026, 12, 21, 8, 5, 0, 0, time.UTC)) {
		t.Errorf("got %v", got)
	}
}

func TestGeminiHold(t *testing.T) {
	at := time.Date(2026, 12, 26, 11, 6, 1, 0, time.UTC)
	for _, c := range []struct {
		refusal, why string
		until        int64
	}{
		{"Antigravity refused the run: resource_exhausted: Reached the limit of 15 running environments; wait for one to stop or delete a conversation.", "too many cloud machines running", at.Add(20 * time.Minute).Unix()},
		{"Antigravity refused the run: resource_exhausted: You've used today's allowance of remote agent environment time, so a new environment can't start right now.", "daily cloud time used up", time.Date(2026, 12, 27, 8, 5, 0, 0, time.UTC).Unix()},
		{"agy exited early", "", 0},
	} {
		if until, why := geminiHold(at, []byte(c.refusal)); until != c.until || why != c.why {
			t.Errorf("%s: got %d %q", c.refusal, until, why)
		}
	}
}

func TestCrowdedCloudPausesBriefly(t *testing.T) {
	r, _ := testRunner(t, &fakeAPI{reply: func(m, p, b string) (int, string) { return 200, "{}" }})
	r.w.c.Factory = t.TempDir()
	os.MkdirAll(filepath.Join(r.w.c.Factory, "gate"), 0o755)
	stub := "#!/bin/sh\necho 'Antigravity refused the run: resource_exhausted: Reached the limit of 15 running environments; wait for one to stop or delete a conversation.' >&2\nexit 1\n"
	os.WriteFile(filepath.Join(r.w.c.Factory, "gate", "agy-remote.sh"), []byte(stub), 0o755)
	if id, ok := r.vendor.dispatch(r, Dispatch{"gemini", "TES-1", "build", "P"}); ok {
		t.Fatalf("dispatched %q", id)
	}
	var until int64
	fmt.Sscan(readTrim(filepath.Join(r.w.c.Dir, "gemini-held-until")), &until)
	if left := time.Until(time.Unix(until, 0)); left < 19*time.Minute || left > 20*time.Minute {
		t.Errorf("paused for %v", left)
	}
}

func TestRunnerVarsScoped(t *testing.T) {
	f := &fakeAPI{reply: func(m, p, b string) (int, string) {
		return 200, `{"data":{"issueCreate":{"issue":{"identifier":"TES-9","url":"u"}}}}`
	}}
	r, _ := testRunner(t, f)
	r.log = func(string) {}
	r.run([]Action{
		Try{Do: LinearCreate{"T", "a", "d", ""}, Then: []Action{Try{Do: Comment{1, "in {id}"}}}},
		LinearCreate{"T", "b", "GET /items/{id}", ""},
		Comment{2, "after {id}"},
	})
	all := strings.Join(f.calls, "\n")
	for _, want := range []string{`"body":"in TES-9"`, `GET /items/{id}`, `"body":"after {id}"`} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %s in\n%s", want, all)
		}
	}
}

func TestDispatchedLine(t *testing.T) {
	got := dispatchedLine(Dispatch{Builder: "gemini", Ticket: "VEN-6", What: "#24 fix"}, "9541", "/d/runs/ventures-VEN-6-gemini-20261217-152256")
	if want := "VEN-6 #24 fix: gemini dispatched run=9541 log=ventures-VEN-6-gemini-20261217-152256"; got != want {
		t.Errorf("got %q", got)
	}
}

func TestDeleteHeadMovesStackedPRs(t *testing.T) {
	for _, tc := range []struct {
		name, stacked string
		listCode      int
		fail          string
		want          string
	}{
		{"none stacked", `[]`, 200, "", "delete"},
		{"moved first", `[{"number":8},{"number":9}]`, 200, "", "move 8, move 9, delete"},
		{"a move fails", `[{"number":8},{"number":9}]`, 200, "8", "move 8"},
		{"list fails", `{}`, 500, "", ""},
	} {
		var did []string
		f := &fakeAPI{reply: func(m, p, b string) (int, string) {
			switch {
			case m == "GET" && strings.HasSuffix(p, "/pulls/7"):
				return 200, `{"head":{"ref":"claude/a","repo":{"full_name":"own/lab"}}}`
			case m == "GET" && strings.HasSuffix(p, "/pulls"):
				return tc.listCode, tc.stacked
			case m == "PATCH":
				n := filepath.Base(p)
				did = append(did, "move "+n)
				if b != `{"base":"dev"}` {
					t.Errorf("%s: body %s", tc.name, b)
				}
				if n == tc.fail {
					return 422, `{"message":"no"}`
				}
			case m == "DELETE":
				did = append(did, "delete")
			}
			return 200, "{}"
		}}
		r, _ := testRunner(t, f)
		r.log = func(string) {}
		r.run([]Action{DeleteHead{7}})
		if got := strings.Join(did, ", "); got != tc.want {
			t.Errorf("%s: %s", tc.name, got)
		}
		if !strings.Contains(strings.Join(f.calls, "\n"), "base=claude%2Fa") {
			t.Errorf("%s: list not filtered by base", tc.name)
		}
	}
}
