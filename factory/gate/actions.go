package main

import (
	"fmt"
	"strings"
)

type Action interface{ Key() string }

type Log struct{ Text string }
type SetStatus struct{ SHA, State, Desc string }
type Comment struct {
	N    int
	Body string
}
type AddLabel struct {
	N     int
	Label string
}
type RemoveLabel struct {
	N     int
	Label string
}
type EnsureLabel struct{ Name, Desc string }
type Merge struct {
	N           int
	SHA, Method string
}
type UpdateBranch struct {
	N   int
	SHA string
}
type DeleteHead struct{ N int }
type SyncIntegration struct{}
type Stamp struct{ Path, SHA string }
type WriteFile struct{ Path, Body string }
type RemoveFile struct{ Path string }
type Touch struct{ Path string }

type Review struct {
	PR     PR
	Ticket string
	Round  int
}
type Land struct {
	PR     PR
	Ask    bool
	Tested bool
}
type Redispatch struct {
	PR   PR
	Task string
}
type ConflictIfUnmergeable struct{ PR PR }
type UpdateFailed struct {
	PR  PR
	Err string
}

type Try struct {
	Do         Action
	Then, Else []Action
}

func (a Log) Key() string         { return "log " + a.Text }
func (a SetStatus) Key() string   { return fmt.Sprintf("status %s %s %s", short(a.SHA), a.State, a.Desc) }
func (a Comment) Key() string     { return fmt.Sprintf("comment #%d %s", a.N, a.Body) }
func (a AddLabel) Key() string    { return fmt.Sprintf("label #%d +%s", a.N, a.Label) }
func (a RemoveLabel) Key() string { return fmt.Sprintf("label #%d -%s", a.N, a.Label) }
func (a EnsureLabel) Key() string { return "ensure-label " + a.Name }
func (a Merge) Key() string       { return fmt.Sprintf("merge #%d %s %s", a.N, a.Method, short(a.SHA)) }
func (a UpdateBranch) Key() string {
	return fmt.Sprintf("update-branch #%d %s", a.N, short(a.SHA))
}
func (a DeleteHead) Key() string      { return fmt.Sprintf("delete-head #%d", a.N) }
func (a SyncIntegration) Key() string { return "sync-integration" }
func (a Stamp) Key() string           { return "stamp " + a.Path + " " + short(a.SHA) }
func (a WriteFile) Key() string       { return "write " + a.Path + " " + a.Body }
func (a RemoveFile) Key() string      { return "rm " + a.Path }
func (a Touch) Key() string           { return "touch " + a.Path }
func (a Review) Key() string {
	return fmt.Sprintf("review #%d round %d %s ticket %s", a.PR.N, a.Round, short(a.PR.SHA), a.Ticket)
}
func (a Land) Key() string {
	if a.Ask {
		return fmt.Sprintf("land #%d ask", a.PR.N)
	}
	return fmt.Sprintf("land #%d", a.PR.N)
}
func (a Redispatch) Key() string {
	first, _, _ := strings.Cut(a.Task, "\n")
	return fmt.Sprintf("redispatch #%d %s", a.PR.N, first)
}
func (a ConflictIfUnmergeable) Key() string {
	return fmt.Sprintf("conflict-if-unmergeable #%d", a.PR.N)
}
func (a UpdateFailed) Key() string { return fmt.Sprintf("update-failed #%d %s", a.PR.N, a.Err) }
func (a Try) Key() string {
	return fmt.Sprintf("%s ? [%s] : [%s]", a.Do.Key(), keys(a.Then...), keys(a.Else...))
}

func keys(as ...Action) string {
	s := make([]string, len(as))
	for i, a := range as {
		s[i] = a.Key()
	}
	return strings.Join(s, "; ")
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
