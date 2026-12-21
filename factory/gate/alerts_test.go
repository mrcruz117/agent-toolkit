package main

import (
	"errors"
	"fmt"
	"net"
	"testing"
	"time"
)

func TestErrClass(t *testing.T) {
	for err, want := range map[error]string{
		&httpError{502, "bad gateway"}:                 "GitHub server error",
		&httpError{401, "bad creds"}:                   "GitHub refused the gate (HTTP 401)",
		&httpError{422, "conflict"}:                    "",
		&net.OpError{Op: "dial", Err: errors.New("x")}: "GitHub unreachable",
		errors.New("linear: Entity not found"):         "",
		errors.New("linear: rate limited"):             "Linear error",
	} {
		if got := errClass("GitHub", err); got != want {
			t.Errorf("%v: %q, want %q", err, got, want)
		}
	}
}

func TestAlertStreaks(t *testing.T) {
	a := newAlerts(nil)
	at := now
	pass := func(errs ...string) [][2]string {
		for _, e := range errs {
			a.apiError("GitHub", "GET x", &httpError{502, e})
		}
		at = at.Add(time.Minute)
		d := a.due(at)
		for _, x := range d {
			a.sent(x[0], at)
		}
		return d
	}
	if d := pass("a"); len(d) != 0 {
		t.Errorf("first: %v", d)
	}
	pass("b")
	if d := pass(); len(d) != 0 {
		t.Errorf("gap: %v", d)
	}
	pass("a")
	pass("a")
	d := pass("a")
	if fmt.Sprint(d) != `[[GitHub server error GET x: gh: a (HTTP 502)]]` {
		t.Errorf("third in a row: %v", d)
	}
	if d := pass("a"); len(d) != 0 {
		t.Errorf("same day: %v", d)
	}
	at = at.Add(24 * time.Hour)
	if d := pass("a"); len(d) != 1 {
		t.Errorf("next day: %v", d)
	}
}

func TestAlertInstantAndOutcomes(t *testing.T) {
	a := newAlerts(nil)
	a.surprise("Codex review: no verdict", "#7 round 1")
	if d := a.due(now); len(d) != 1 || d[0][0] != "Codex review: no verdict" {
		t.Fatalf("instant: %v", d)
	}
	a.sent("Codex review: no verdict", now)
	a.surprise("Codex review: no verdict", "#8 round 1")
	if d := a.due(now.Add(time.Hour)); len(d) != 0 {
		t.Errorf("deduped: %v", d)
	}
	a.outcome("build", true, "TES-1")
	a.outcome("build", true, "TES-2")
	a.outcome("build", false, "")
	a.outcome("build", true, "TES-3")
	a.outcome("build", true, "TES-4")
	if d := a.due(now); len(d) != 0 {
		t.Errorf("reset by a good build: %v", d)
	}
	a.outcome("build", true, "TES-5")
	if d := a.due(now); len(d) != 1 || d[0][0] != "3 builds in a row opened no PR" || d[0][1] != "TES-5" {
		t.Errorf("streak: %v", d)
	}
	b := newAlerts([]byte(`{"pass":4,"causes":{},"outcomes":{"review":2}}`))
	b.outcome("review", true, "#9")
	if d := b.due(now); len(d) != 1 {
		t.Errorf("loaded streak: %v", d)
	}
}

func TestLinearAuthError(t *testing.T) {
	e := &httpError{401, `{"errors":[{"message":"Authentication required, not authenticated","extensions":{"code":"AUTHENTICATION_ERROR"}}]}`}
	if got := errClass("Linear", e); got != "Linear refused the gate (HTTP 401)" {
		t.Errorf("class %q", got)
	}
	if got := e.Error(); got != "gh: Authentication required, not authenticated (HTTP 401)" {
		t.Errorf("text %q", got)
	}
}
