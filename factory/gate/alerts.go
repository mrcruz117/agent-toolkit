package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sort"
	"strings"
	"time"
)

const (
	alertStreak = 3
	alertEvery  = 24 * time.Hour
)

type causeState struct {
	Streak  int    `json:"streak"`
	Pass    int64  `json:"pass"`
	Alerted int64  `json:"alerted"`
	Detail  string `json:"detail"`
}

type alertState struct {
	Pass     int64                  `json:"pass"`
	Causes   map[string]*causeState `json:"causes"`
	Outcomes map[string]int         `json:"outcomes"`
}

type Alerts struct {
	st      alertState
	errs    map[string]string
	instant map[string]string
}

func newAlerts(b []byte) *Alerts {
	a := &Alerts{errs: map[string]string{}, instant: map[string]string{}}
	json.Unmarshal(b, &a.st)
	if a.st.Causes == nil {
		a.st.Causes = map[string]*causeState{}
	}
	if a.st.Outcomes == nil {
		a.st.Outcomes = map[string]int{}
	}
	return a
}

func errClass(service string, err error) string {
	var he *httpError
	var ne net.Error
	switch {
	case errors.As(err, &he) && he.Status >= 500:
		return service + " server error"
	case errors.As(err, &he) && (he.Status == 401 || he.Status == 403):
		return fmt.Sprintf("%s refused the gate (HTTP %d)", service, he.Status)
	case errors.As(err, &he):
		return ""
	case errors.As(err, &ne):
		return service + " unreachable"
	case strings.HasPrefix(err.Error(), "linear: "):
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			return ""
		}
		return "Linear error"
	}
	return service + " call failed"
}

func (a *Alerts) apiError(service, what string, err error) {
	if a == nil {
		return
	}
	if cls := errClass(service, err); cls != "" {
		a.errs[cls] = what + ": " + err.Error()
	}
}

func (a *Alerts) surprise(cause, detail string) {
	if a != nil {
		a.instant[cause] = detail
	}
}

var streakCause = map[string]string{
	"review":   "3 reviews in a row ended without a verdict",
	"dispatch": "3 builder starts in a row failed",
	"build":    "3 builds in a row opened no PR",
}

func (a *Alerts) outcome(kind string, bad bool, detail string) {
	if a == nil {
		return
	}
	if !bad {
		a.st.Outcomes[kind] = 0
		return
	}
	a.st.Outcomes[kind]++
	if a.st.Outcomes[kind] >= alertStreak {
		a.instant[streakCause[kind]] = detail
	}
}

func (a *Alerts) due(now time.Time) [][2]string {
	a.st.Pass++
	for cause, detail := range a.errs {
		cs := a.st.Causes[cause]
		if cs == nil {
			cs = &causeState{}
			a.st.Causes[cause] = cs
		}
		if cs.Pass == a.st.Pass-1 {
			cs.Streak++
		} else {
			cs.Streak = 1
		}
		cs.Pass, cs.Detail = a.st.Pass, detail
	}
	var out [][2]string
	send := func(cause, detail string) {
		cs := a.st.Causes[cause]
		if cs == nil {
			cs = &causeState{}
			a.st.Causes[cause] = cs
		}
		if now.Unix()-cs.Alerted >= int64(alertEvery/time.Second) {
			out = append(out, [2]string{cause, detail})
		}
	}
	for cause := range a.errs {
		if a.st.Causes[cause].Streak >= alertStreak {
			send(cause, a.errs[cause])
		}
	}
	for cause, detail := range a.instant {
		send(cause, detail)
	}
	for cause, cs := range a.st.Causes {
		if _, live := a.errs[cause]; !live && cs.Pass < a.st.Pass && now.Unix()-cs.Alerted >= int64(alertEvery/time.Second) {
			if _, inst := a.instant[cause]; !inst {
				delete(a.st.Causes, cause)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	a.errs, a.instant = map[string]string{}, map[string]string{}
	return out
}

func (a *Alerts) sent(cause string, now time.Time) {
	if cs := a.st.Causes[cause]; cs != nil {
		cs.Alerted = now.Unix()
	}
}

func (a *Alerts) save(path string) error {
	b, err := json.MarshalIndent(a.st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func alertBody(name, cause, detail string) string {
	return fmt.Sprintf("**Gate alert** (%s): %s\n\n%s\n\nThe gate sends this at most once a day per cause.", name, cause, detail)
}
