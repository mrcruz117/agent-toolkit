package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (w *World) headAfter(pr PR) string {
	for range 10 {
		var now struct{ Head struct{ SHA string } }
		if w.gh.Do("GET", fmt.Sprintf("repos/%s/pulls/%d", w.c.Repo, pr.N), nil, &now) == nil && now.Head.SHA != "" && now.Head.SHA != pr.SHA {
			return now.Head.SHA
		}
		time.Sleep(time.Second)
	}
	return ""
}

func (w *World) openPRs() ([]PR, error) {
	type ghPR struct {
		Number int
		Draft  bool
		Body   *string
		Head   struct{ SHA, Ref string }
		Base   struct{ Ref string }
		Labels []struct{ Name string }
	}
	raw, err := pages[ghPR](w.gh, fmt.Sprintf("repos/%s/pulls?state=open&per_page=100", w.c.Repo))
	if err != nil {
		return nil, err
	}
	var out []PR
	for _, p := range raw {
		pr := PR{N: p.Number, SHA: p.Head.SHA, Base: p.Base.Ref, Head: p.Head.Ref}
		if p.Body != nil {
			pr.Body = *p.Body
		}
		parked := false
		for _, l := range p.Labels {
			pr.Labels = append(pr.Labels, l.Name)
			parked = parked || l.Name == "parked"
		}
		if !p.Draft && !parked {
			out = append(out, pr)
		}
	}
	return out, nil
}

var blockedLine = regexp.MustCompile(`Blocked by:([^\n]*)`)
var linearRef = regexp.MustCompile(`[A-Z][A-Z0-9]*-[0-9]+`)

func (w *World) candidates() []Candidate {
	if w.c.Tracker != "linear" || w.c.LinearTeam == "" {
		return nil
	}
	var out struct {
		Issues struct {
			Nodes []struct {
				Identifier  string
				Description string
				Labels      struct{ Nodes []struct{ Name string } }
			}
		}
	}
	if w.lin.Query(`query($k: String!) { issues(filter: {team: {key: {eq: $k}}, state: {type: {eq: "unstarted"}}, labels: {name: {in: ["gemini", "codex"]}}}, first: 20) { nodes { identifier description labels { nodes { name } } } } }`,
		map[string]any{"k": w.c.LinearTeam}, &out) != nil {
		return nil
	}
	var cs []Candidate
	for _, n := range out.Issues.Nodes {
		c := Candidate{Ticket: n.Identifier}
		for _, l := range n.Labels.Nodes {
			if l.Name == "gemini" || l.Name == "codex" {
				c.Builder = l.Name
				break
			}
		}
		if m := blockedLine.FindStringSubmatch(n.Description); m != nil {
			c.Blocked = linearRef.FindAllString(m[1], -1)
		}
		cs = append(cs, c)
	}
	return cs
}

type livePickup struct {
	w *World
	t Candidate
}

func (p livePickup) blockerDone(id string) bool {
	var out struct {
		Issue *struct{ State struct{ Type string } }
	}
	if p.w.lin.Query(`query($id: String!) { issue(id: $id) { state { type } } }`, map[string]any{"id": id}, &out) != nil || out.Issue == nil {
		return false
	}
	return out.Issue.State.Type == "completed" || out.Issue.State.Type == "canceled"
}

func (p livePickup) facts() PickupFacts {
	f := PickupFacts{BlockersDone: map[string]bool{}}
	for _, b := range p.t.Blocked {
		if !p.blockerDone(b) {
			return f
		}
		f.BlockersDone[b] = true
	}
	if p.t.Builder == "gemini" && p.w.held() {
		f.Held = true
		return f
	}
	var out struct {
		Issue *struct {
			State struct{ ID string }
			Team  struct {
				States struct {
					Nodes []struct {
						ID       string
						Position float64
					}
				}
			}
		}
	}
	if p.w.lin.Query(`query($id: String!) { issue(id: $id) { state { id } team { states(filter: {type: {eq: "started"}}) { nodes { id position } } } } }`,
		map[string]any{"id": p.t.Ticket}, &out) == nil && out.Issue != nil {
		ns := out.Issue.Team.States.Nodes
		sort.SliceStable(ns, func(i, j int) bool { return ns[i].Position < ns[j].Position })
		if len(ns) > 0 {
			f.Started = ns[0].ID
		}
		f.Current = out.Issue.State.ID
	}
	if f.Started != "" {
		f.Prompt = p.w.builderPrompt(p.t.Ticket, p.t.Builder, pickupTask(p.w.c, p.t))
	}
	return f
}

func (w *World) lastErrLine(ticket, builder string) string {
	files, _ := filepath.Glob(w.c.runs(fmt.Sprintf("%s-%s-%s-*.err", w.c.Name, ticket, builder)))
	newest, at := "", time.Time{}
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && st.ModTime().After(at) {
			newest, at = f, st.ModTime()
		}
	}
	if newest == "" {
		return ""
	}
	lines := strings.Split(strings.TrimRight(readTrim(newest), "\n"), "\n")
	return lines[len(lines)-1]
}

func (w *World) builds() []BuildRecord {
	files, _ := filepath.Glob(w.c.runs(w.c.Name + "-build-*"))
	var out []BuildRecord
	for _, f := range files {
		t := f[strings.LastIndex(f, "-build-")+len("-build-"):]
		if strings.Contains(t, ".") {
			continue
		}
		b, _ := readBuild(f)
		b.Ticket = t
		out = append(out, b)
	}
	return out
}

func (w *World) prHeads() []string {
	var raw []struct {
		Head struct{ Ref string }
	}
	if w.gh.Do("GET", fmt.Sprintf("repos/%s/pulls?state=all&per_page=100", w.c.Repo), nil, &raw) != nil {
		return nil
	}
	var out []string
	for _, p := range raw {
		out = append(out, p.Head.Ref)
	}
	return out
}

func (w *World) upkeepFacts() (UpkeepFacts, bool) {
	var f UpkeepFacts
	if w.c.Tracker != "linear" || w.c.LinearTeam == "" {
		return f, false
	}
	type ghIssue struct {
		Number      int
		Title       string
		HTMLURL     string `json:"html_url"`
		NodeID      string `json:"node_id"`
		Body        *string
		PullRequest any `json:"pull_request"`
		Labels      []struct{ Name string }
	}
	raw, err := pages[ghIssue](w.gh, fmt.Sprintf("repos/%s/issues?state=open&per_page=100", w.c.Repo))
	if err != nil {
		return f, false
	}
	var issues []Issue
	for _, r := range raw {
		if r.PullRequest != nil {
			continue
		}
		is := Issue{N: r.Number, Title: r.Title, URL: r.HTMLURL, NodeID: r.NodeID}
		if r.Body != nil {
			is.Body = *r.Body
		}
		for _, l := range r.Labels {
			is.Labels = append(is.Labels, l.Name)
		}
		issues = append(issues, is)
	}
	f.Up, f.Health = splitUpkeep(issues)
	last, err := strconv.ParseInt(readTrim(w.c.upkeepSeen()), 10, 64)
	if err != nil || last < 0 {
		last = 0
	}
	if f.Up != nil {
		cs, err := pages[ghComment](w.gh, fmt.Sprintf("repos/%s/issues/%d/comments?per_page=100", w.c.Repo, f.Up.N))
		if err != nil {
			return f, false
		}
		for _, c := range cs {
			if c.ID > last {
				f.New = append(f.New, IssueComment{c.ID, c.HTMLURL, c.Body})
			}
		}
	}
	if len(f.Health) == 0 && len(f.New) == 0 {
		return f, true
	}
	var out struct {
		Teams struct {
			Nodes []struct {
				ID     string
				Labels struct{ Nodes []struct{ ID string } }
				Issues struct{ Nodes []struct{ ID string } }
			}
		}
	}
	if w.lin.Query(`query($k: String!) { teams(filter: {key: {eq: $k}}) { nodes { id labels(filter: {name: {eq: "health"}}) { nodes { id } } issues(filter: {title: {eq: "upkeep"}}) { nodes { id } } } } }`,
		map[string]any{"k": w.c.LinearTeam}, &out) == nil && len(out.Teams.Nodes) > 0 {
		n := out.Teams.Nodes[0]
		f.Team = &LinearTeam{ID: n.ID}
		if len(n.Labels.Nodes) > 0 {
			f.Team.HealthLabel = n.Labels.Nodes[0].ID
		}
		if len(n.Issues.Nodes) > 0 {
			f.Team.UpkeepIssue = n.Issues.Nodes[0].ID
		}
	}
	if f.Team == nil {
		return f, true
	}
	f.Moved, f.MovedErr = map[int]bool{}, map[int]bool{}
	for _, h := range f.Health {
		cs, err := pages[ghComment](w.gh, fmt.Sprintf("repos/%s/issues/%d/comments?per_page=100", w.c.Repo, h.N))
		if err != nil {
			f.MovedErr[h.N] = true
			continue
		}
		for _, c := range cs {
			if strings.HasPrefix(c.Body, "Moved to Linear") {
				f.Moved[h.N] = true
			}
		}
	}
	return f, true
}

func (w *World) reportFacts() ReportFacts {
	f := ReportFacts{
		Started: readTrim(filepath.Join(w.c.Dir, "upkeep", w.c.Name+".started")),
		Checked: readTrim(filepath.Join(w.c.Dir, "upkeep", w.c.Name+".checked")),
	}
	if w.c.Tracker != "linear" || w.c.LinearTeam == "" {
		f.Started = ""
	}
	return f
}

func (w *World) reportQuery(f *ReportFacts) {
	var t int64
	fmt.Sscan(f.Started, &t)
	var out struct {
		Teams struct {
			Nodes []struct {
				ID     string
				Labels struct{ Nodes []struct{ ID string } }
				Issues struct {
					Nodes []struct {
						Comments struct{ Nodes []struct{ ID string } }
					}
				}
			}
		}
	}
	err := w.lin.Query(`query($k: String!, $s: DateTimeOrDuration!) { teams(filter: {key: {eq: $k}}) { nodes { id labels(filter: {name: {eq: "health"}}) { nodes { id } } issues(filter: {title: {eq: "upkeep"}}) { nodes { comments(filter: {createdAt: {gt: $s}}) { nodes { id } } } } } } }`,
		map[string]any{"k": w.c.LinearTeam, "s": time.Unix(t, 0).UTC().Format("2006-01-02T15:04:05Z")}, &out)
	if err != nil || len(out.Teams.Nodes) == 0 {
		f.QueryFailed = true
		return
	}
	n := out.Teams.Nodes[0]
	f.Team = &LinearTeam{ID: n.ID}
	if len(n.Labels.Nodes) > 0 {
		f.Team.HealthLabel = n.Labels.Nodes[0].ID
	}
	if len(n.Issues.Nodes) > 0 {
		f.Comments = len(n.Issues.Nodes[0].Comments.Nodes)
	}
}

func (w *World) archiveFacts() ArchiveFacts {
	exists := func(n string) bool { _, err := os.Stat(filepath.Join(w.c.Dir, n)); return err == nil }
	f := ArchiveFacts{Stopped: exists("archive-stopped"), Due: exists("archive-due")}
	if st, err := os.Stat(filepath.Join(w.c.Dir, "archive-last")); err == nil {
		f.HasLast, f.LastAge = true, w.now().Sub(st.ModTime())
	}
	return f
}

func (w *World) geminiWaitingLast() int64 {
	var t int64
	fmt.Sscan(readTrim(filepath.Join(w.c.Dir, fmt.Sprintf("gemini-waiting-%s.last", w.c.Name))), &t)
	return t
}

type liveBuild struct {
	w *World
	b BuildRecord
}

func readBuild(path string) (BuildRecord, bool) {
	text := readTrim(path)
	if text == "" {
		return BuildRecord{}, false
	}
	var b BuildRecord
	fmt.Sscan(text, &b.At, &b.Run)
	return b, true
}

func (l liveBuild) Retry() (BuildRecord, bool) { return readBuild(l.w.c.retryFile(l.b.Ticket)) }
func (l liveBuild) Builder() (string, bool)    { return l.w.builderOf(l.b.Ticket) }
func (l liveBuild) Held() bool                 { return l.w.held() }

func (l liveBuild) BranchPushed() bool {
	v, ok := l.Builder()
	if !ok {
		return true
	}
	err := l.w.gh.Do("GET", fmt.Sprintf("repos/%s/branches/%s/%s", l.w.c.Repo, v, strings.ToLower(l.b.Ticket)), nil, nil)
	if he, ok := err.(*httpError); ok && he.Status == 404 {
		return false
	}
	return true
}

func (l liveBuild) LocalStuck() bool {
	if !strings.HasPrefix(l.b.Run, "local-") {
		return false
	}
	files, _ := filepath.Glob(l.w.c.runs(fmt.Sprintf("%s-%s-*-*.log", l.w.c.Name, l.b.Ticket)))
	newest, at := "", time.Time{}
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && st.ModTime().After(at) {
			newest, at = f, st.ModTime()
		}
	}
	for _, line := range strings.Split(readTrim(newest), "\n") {
		if strings.HasPrefix(strings.TrimLeft(line, " "), "STUCK:") {
			return true
		}
	}
	return false
}

func (l liveBuild) Unfinished(run string) string {
	if !strings.HasPrefix(run, "local-") {
		return ""
	}
	return readTrim(filepath.Join(l.w.c.Dir, "local", run, "saved"))
}

func (l liveBuild) Started() bool {
	var out struct {
		Issue *struct{ State struct{ Type string } }
	}
	if l.w.lin.Query(`query($id: String!) { issue(id: $id) { state { type } } }`, map[string]any{"id": l.b.Ticket}, &out) != nil || out.Issue == nil {
		return false
	}
	return out.Issue.State.Type == "started"
}

func (l liveBuild) Prompt(v string) string {
	return l.w.builderPrompt(l.b.Ticket, v, pickupTask(l.w.c, Candidate{Ticket: l.b.Ticket, Builder: v}))
}
