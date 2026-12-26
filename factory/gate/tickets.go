package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

type LinearMove struct{ Ticket, State string }
type LinearComment struct{ Ticket, Body string }
type RecordBuild struct{ Path string }
type Stop struct{}
type Outcome struct {
	Kind   string
	Bad    bool
	Detail string
}

func (a Outcome) Key() string { return fmt.Sprintf("outcome %s bad=%v %s", a.Kind, a.Bad, a.Detail) }

type BuildFailed struct{ Ticket, Builder, Ready string }

func (a LinearMove) Key() string    { return fmt.Sprintf("linear-move %s %s", a.Ticket, a.State) }
func (a LinearComment) Key() string { return fmt.Sprintf("linear-comment %s %s", a.Ticket, a.Body) }
func (a RecordBuild) Key() string   { return "record-build " + a.Path }
func (a Stop) Key() string          { return "stop" }
func (a BuildFailed) Key() string   { return fmt.Sprintf("build-failed %s %s", a.Ticket, a.Builder) }

func (c Config) buildFile(t string) string { return c.runs(fmt.Sprintf("%s-build-%s", c.Name, t)) }

type Candidate struct {
	Ticket, Builder string
	Blocked         []string
}

type PickupFacts struct {
	BlockersDone map[string]bool
	Held         bool
	Started      string
	Current      string
	Prompt       string
}

func comment(t, body string) Action {
	return Try{Do: LinearComment{t, body}, Else: []Action{Log{t + ": comment failed"}}}
}

func decidePickup(c Config, t Candidate, f PickupFacts) []Action {
	for _, b := range t.Blocked {
		if !f.BlockersDone[b] {
			return nil
		}
	}
	if t.Builder == "gemini" && f.Held {
		return nil
	}
	fail := []Action{Log{t.Ticket + ": cannot move to started"}}
	if f.Started == "" {
		return fail
	}
	return []Action{Try{
		Do: LinearMove{t.Ticket, f.Started},
		Then: []Action{Try{
			Do: Dispatch{t.Builder, t.Ticket, "build", f.Prompt},
			Then: []Action{
				RecordBuild{c.buildFile(t.Ticket)},
				RemoveFile{c.retryFile(t.Ticket)},
				comment(t.Ticket, fmt.Sprintf("The gate started a %s build, run {run}.", t.Builder)),
			},
			Else: []Action{BuildFailed{t.Ticket, t.Builder, f.Current}},
		}},
		Else: fail,
	}}
}

func pickupTask(c Config, t Candidate) string {
	return fmt.Sprintf("Task: build this ticket. Branch %s/%s from origin/%s, push it, and open one PR into %s.", t.Builder, strings.ToLower(t.Ticket), c.Integration, c.Integration)
}

func decideBuildFailed(a BuildFailed, heldNow bool, lastErr string) []Action {
	if a.Builder == "gemini" && heldNow {
		back := Try{Do: LinearMove{a.Ticket, a.Ready}, Else: []Action{Log{a.Ticket + ": cannot move back to ready"}}}
		if strings.Contains(lastErr, tooManyRunning) {
			return []Action{back}
		}
		return []Action{
			back,
			comment(a.Ticket, "Gemini's daily cloud machine time is used up. This stays in the queue; the gate starts it after the reset at midnight Pacific."),
		}
	}
	if len(lastErr) > 300 {
		lastErr = lastErr[:300]
	}
	return []Action{comment(a.Ticket, fmt.Sprintf("The gate could not start a %s build: %s Move this back to the ready state to retry.", a.Builder, lastErr))}
}

type BuildRecord struct {
	Ticket string
	At     int64
	Run    string
}

type BuildFacts interface {
	Retry() (BuildRecord, bool)
	Builder() (string, bool)
	BranchPushed() bool
	Held() bool
	LocalStuck() bool
	Unfinished(run string) string
	Started() bool
	Prompt(builder string) string
}

func (c Config) retryFile(t string) string { return c.buildFile(t) + ".retry" }

const localSaveTime = 2 * time.Minute

func decideBuildWatch(c Config, now time.Time, b BuildRecord, heads []string, f BuildFacts) []Action {
	lim := func(b BuildRecord) int64 {
		wait := c.BuilderTimeout
		if strings.HasPrefix(b.Run, "local-") {
			wait += localSaveTime
		}
		return int64(wait / time.Second)
	}
	if now.Unix()-b.At <= lim(b) {
		return nil
	}
	clear := []Action{RemoveFile{c.buildFile(b.Ticket)}, RemoveFile{c.retryFile(b.Ticket)}}
	suffix := "/" + strings.ToLower(b.Ticket)
	for _, h := range heads {
		if strings.HasSuffix(strings.ToLower(h), suffix) {
			return append(clear, Outcome{"build", false, ""})
		}
	}
	retry, retried := f.Retry()
	if retried && now.Unix()-retry.At <= lim(retry) {
		return nil
	}
	run := b.Run
	if retried {
		run = retry.Run
	}
	mins := int(c.BuilderTimeout / time.Minute)
	saved := ""
	if branch := f.Unfinished(run); branch != "" {
		saved = fmt.Sprintf(" Its unfinished work is on branch %s.", branch)
	}
	note := Try{
		Do:   LinearComment{b.Ticket, fmt.Sprintf("The gate build run %s opened no PR within %d minutes. It may have stopped with STUCK; check the run in Antigravity. Move this back to the ready state to retry.%s", run, mins, saved)},
		Then: append([]Action{Log{fmt.Sprintf("%s build: no PR after %dm, ticket told", b.Ticket, mins)}}, append(clear, Outcome{"build", true, b.Ticket + " run " + run})...),
	}
	if retried {
		return []Action{note}
	}
	v, ok := f.Builder()
	if !ok || f.BranchPushed() || v == "gemini" && f.Held() || f.LocalStuck() || !f.Started() {
		return []Action{note}
	}
	return []Action{Try{
		Do: Dispatch{v, b.Ticket, "build", f.Prompt(v)},
		Then: []Action{
			RecordBuild{c.retryFile(b.Ticket)},
			Log{fmt.Sprintf("%s build: no PR after %dm, started again", b.Ticket, mins)},
			comment(b.Ticket, fmt.Sprintf("The gate build run %s opened no PR within %d minutes, so the gate started it once more, run {run}.%s", b.Run, mins, saved)),
		},
		Else: []Action{note},
	}}
}

type StartArchive struct{}
type RunGeminiWaiting struct{}

func (StartArchive) Key() string     { return "start-archive" }
func (RunGeminiWaiting) Key() string { return "gemini-waiting" }

type ArchiveFacts struct {
	Stopped, Due bool
	LastAge      time.Duration
	HasLast      bool
}

func decideArchive(c Config, f ArchiveFacts) []Action {
	if f.Stopped {
		return nil
	}
	recent := f.HasLast && (f.LastAge+time.Minute-time.Nanosecond)/time.Minute < 60
	if !f.Due && recent {
		return nil
	}
	return []Action{Try{Do: StartArchive{}, Then: []Action{
		RemoveFile{filepath.Join(c.Dir, "archive-due")},
		Touch{filepath.Join(c.Dir, "archive-last")},
	}}}
}

func decideGeminiWaiting(c Config, now time.Time, last int64) []Action {
	if !c.GeminiWatch || c.Tracker != "linear" || now.Unix()-last < int64(c.GeminiWatchEvery/time.Second) {
		return nil
	}
	return []Action{
		WriteFile{filepath.Join(c.Dir, fmt.Sprintf("gemini-waiting-%s.last", c.Name)), fmt.Sprintf("%d\n", now.Unix())},
		RunGeminiWaiting{},
	}
}
