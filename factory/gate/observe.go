package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type World struct {
	mu      sync.Mutex
	testing sync.Mutex
	origin  string

	testingPR int
	holding   bool
	holdRead  time.Time

	freed  *sync.Cond
	again  map[int]bool
	c      Config
	gh     *GitHub
	lin    *Linear
	now    func() time.Time
	alerts *Alerts
}

func (w *World) reviewAgain(n int, on bool) {
	if w.freed == nil {
		w.freed, w.again = sync.NewCond(&w.mu), map[int]bool{}
	}
	if on {
		w.again[n] = true
		return
	}
	delete(w.again, n)
	w.freed.Broadcast()
}

func (w *World) waitForAgain(n int, log func(string)) {
	if len(w.again) == 0 || w.again[n] {
		return
	}
	for o := range w.again {
		log(fmt.Sprintf("#%d merge waits for #%d, which passed before and is reviewed again", n, o))
	}
	for len(w.again) > 0 {
		w.freed.Wait()
	}
}

func readStamped(path string) (Stamped, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Stamped{}, false
	}
	var s Stamped
	var second int64
	n, _ := fmt.Sscan(string(b), &s.SHA, &second)
	if n < 1 {
		return Stamped{}, false
	}
	s.At, s.N = second, int(second)
	return s, true
}

func readTrim(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimRight(string(b), "\n")
}

func (w *World) cloudHeld() bool {
	var until int64
	fmt.Sscan(readTrim(filepath.Join(w.c.Dir, "gemini-held-until")), &until)
	return w.now().Unix() < until
}

func (w *World) localFree() bool {
	if !w.c.GeminiLocal {
		return false
	}
	out, _ := exec.Command(w.c.TmuxBin, "-L", "factory-local", "ls").Output()
	return strings.Count(string(out), "\n") < w.c.GeminiLocalMax
}

func (w *World) held() bool { return w.cloudHeld() && !w.localFree() }

func (w *World) issueText(ref string) (string, bool) {
	if w.c.Tracker == "github" {
		var is struct {
			Number      int
			Title       string
			Body        string
			PullRequest any `json:"pull_request"`
		}
		if w.gh.Do("GET", fmt.Sprintf("repos/%s/issues/%s", w.c.Repo, strings.TrimPrefix(ref, "#")), nil, &is) != nil || is.PullRequest != nil {
			return "", false
		}
		return strings.TrimRight(fmt.Sprintf("#%d %s\n\n%s", is.Number, is.Title, is.Body), "\n"), true
	}
	var out struct {
		Issue *struct{ Identifier, Title, Description string }
	}
	if w.lin.Query(`query($id: String!) { issue(id: $id) { identifier title description } }`, map[string]any{"id": ref}, &out) != nil || out.Issue == nil {
		return "", false
	}
	return strings.TrimRight(fmt.Sprintf("%s %s\n\n%s", out.Issue.Identifier, out.Issue.Title, out.Issue.Description), "\n"), true
}

func (w *World) builderOf(ticket string) (string, bool) {
	if w.c.Tracker != "linear" {
		return "", false
	}
	var out struct {
		Issue *struct {
			Labels struct{ Nodes []struct{ Name string } }
		}
	}
	if w.lin.Query(`query($id: String!) { issue(id: $id) { labels { nodes { name } } } }`, map[string]any{"id": ticket}, &out) != nil || out.Issue == nil {
		return "", false
	}
	for _, l := range out.Issue.Labels.Nodes {
		if l.Name == "gemini" || l.Name == "codex" {
			return l.Name, true
		}
	}
	return "", false
}

func (w *World) builderPrompt(ticket, builder, task string) string {
	tbody, ok := w.issueText(ticket)
	if !ok {
		return ""
	}
	sbody := "none"
	if spec := refAfter(w.c.Tracker, "spec:", tbody); spec != "" {
		sbody, _ = w.issueText(spec)
	}
	return builderPrompt(w.c, ticket, builder, task, tbody, sbody)
}

type ghStatus struct {
	State       string
	Context     string
	Description string
	UpdatedAt   string `json:"updated_at"`
	Creator     struct{ Login string }
}

type ghComment struct {
	ID        int64
	Body      string
	HTMLURL   string `json:"html_url"`
	CreatedAt string `json:"created_at"`
	User      struct{ Login string }
}

type ghReview struct {
	ID          int64
	Body        string
	State       string
	CommitID    string `json:"commit_id"`
	SubmittedAt string `json:"submitted_at"`
	User        struct{ Login string }
}

type livePR struct {
	w  *World
	pr PR

	statuses   []ghStatus
	statusErr  error
	statusRead bool
	files      []string
	filesErr   error
	filesRead  bool
	cmp        *struct {
		Behind int                  `json:"behind_by"`
		Base   struct{ SHA string } `json:"merge_base_commit"`
	}
	cmpErr   error
	ticket   *string
	ticketOK bool
	rounds   *int
	roundsOK bool
}

func (p *livePR) loadStatuses() error {
	if !p.statusRead {
		p.statusRead = true
		p.statuses, p.statusErr = []ghStatus{}, nil
		p.statusErr = p.w.gh.Do("GET", fmt.Sprintf("repos/%s/commits/%s/statuses?per_page=100", p.w.c.Repo, p.pr.SHA), nil, &p.statuses)
	}
	return p.statusErr
}

func (p *livePR) latest(context, by string) (Status, bool) {
	if p.loadStatuses() != nil {
		return Status{}, false
	}
	for _, s := range p.statuses {
		if s.Context == context && (by == "" || s.Creator.Login == by) {
			at, _ := time.Parse(time.RFC3339, s.UpdatedAt)
			return Status{s.State, at, s.Description}, true
		}
	}
	return Status{State: "none"}, true
}

func (p *livePR) Status() (Status, bool)       { return p.latest("codex-review", p.w.c.Bot()) }
func (p *livePR) VerifyStatus() (Status, bool) { return p.latest("factory-verify", "") }

func (p *livePR) Files() ([]string, bool) {
	if !p.filesRead {
		p.filesRead = true
		var fs []struct{ Filename string }
		fs, p.filesErr = pages[struct{ Filename string }](p.w.gh, fmt.Sprintf("repos/%s/pulls/%d/files?per_page=100", p.w.c.Repo, p.pr.N))
		for _, f := range fs {
			p.files = append(p.files, f.Filename)
		}
	}
	return p.files, p.filesErr == nil
}

func (p *livePR) compare() bool {
	if p.cmp == nil && p.cmpErr == nil {
		p.cmp = &struct {
			Behind int                  `json:"behind_by"`
			Base   struct{ SHA string } `json:"merge_base_commit"`
		}{}
		if p.cmpErr = p.w.gh.Do("GET", fmt.Sprintf("repos/%s/compare/%s...%s", p.w.c.Repo, p.w.c.Integration, p.pr.SHA), nil, p.cmp); p.cmpErr != nil {
			p.cmp = nil
		}
	}
	return p.cmpErr == nil
}

func (p *livePR) MergeBase() (string, bool) {
	if !p.compare() {
		return "", false
	}
	return p.cmp.Base.SHA, true
}

func (p *livePR) Behind() (int, bool) {
	if !p.compare() {
		return 0, false
	}
	return p.cmp.Behind, true
}

func (p *livePR) FactoryBlock(file, ref string) string {
	text, err := p.w.gh.Raw(fmt.Sprintf("repos/%s/contents/%s?ref=%s", p.w.c.Repo, file, ref))
	if err != nil {
		return ""
	}
	return factoryBlock(text)
}

func (p *livePR) Ticket() (string, bool) {
	if p.ticket == nil {
		ref := ticketRef(p.w.c.Tracker, p.pr.Body)
		p.ticket = &ref
		p.ticketOK = ref != ""
		for _, r := range ticketRefs(p.w.c.Tracker, p.pr.Body) {
			text, ok := p.w.issueText(r)
			p.ticketOK = p.ticketOK && ok && text != ""
		}
	}
	return *p.ticket, p.ticketOK
}

func (p *livePR) FailRounds() (int, bool) {
	if p.rounds == nil {
		n, ok := p.failRounds()
		p.rounds, p.roundsOK = &n, ok
	}
	return *p.rounds, p.roundsOK
}

var trailingSpace = regexp.MustCompile(`\s+$`)

func (p *livePR) failRounds() (int, bool) {
	cs, err := pages[ghComment](p.w.gh, fmt.Sprintf("repos/%s/issues/%d/comments?per_page=100", p.w.c.Repo, p.pr.N))
	if err != nil {
		return 0, false
	}
	since := ""
	for _, c := range cs {
		if strings.HasPrefix(c.Body, "**Codex review** stopped after") {
			since = c.CreatedAt
		}
	}
	rs, err := pages[ghReview](p.w.gh, fmt.Sprintf("repos/%s/pulls/%d/reviews?per_page=100", p.w.c.Repo, p.pr.N))
	if err != nil {
		return 0, false
	}
	n := 0
	for _, r := range rs {
		if r.User.Login != p.w.c.Bot() || r.SubmittedAt <= since || !strings.HasPrefix(r.Body, "**Codex review**") {
			continue
		}
		b := trailingSpace.ReplaceAllString(r.Body, "")
		if !strings.HasSuffix(b, "VERDICT: PASS") && !strings.HasSuffix(b, noAnswer) {
			n++
		}
	}
	return n, true
}

func (p *livePR) Builder(ticket string) (string, bool) { return p.w.builderOf(ticket) }

func (p *livePR) StuckSince(at time.Time) (string, bool) {
	stamp := at.UTC().Format("2006-01-02T15:04:05Z")
	cs, err := pages[ghComment](p.w.gh, fmt.Sprintf("repos/%s/issues/%d/comments?since=%s&per_page=100", p.w.c.Repo, p.pr.N, stamp))
	if err != nil {
		return "", false
	}
	url := ""
	for _, c := range cs {
		if c.CreatedAt >= stamp && strings.HasPrefix(strings.TrimLeft(c.Body, " "), "STUCK:") {
			url = c.HTMLURL
		}
	}
	return url, true
}

func (p *livePR) OwnerApproved() bool {
	rs, err := pages[ghReview](p.w.gh, fmt.Sprintf("repos/%s/pulls/%d/reviews?per_page=100", p.w.c.Repo, p.pr.N))
	if err != nil {
		return false
	}
	last := ""
	for _, r := range rs {
		if r.User.Login == p.w.c.Owner() && r.CommitID == p.pr.SHA && r.State != "COMMENTED" {
			last = r.State
		}
	}
	return last == "APPROVED"
}

func (p *livePR) Mergeable() string {
	var pr struct{ Mergeable *bool }
	if p.w.gh.Do("GET", fmt.Sprintf("repos/%s/pulls/%d", p.w.c.Repo, p.pr.N), nil, &pr) != nil {
		return ""
	}
	if pr.Mergeable == nil {
		return "null"
	}
	return fmt.Sprint(*pr.Mergeable)
}

func (p *livePR) Held() bool                   { return p.w.held() }
func (p *livePR) Wait() (Stamped, bool)        { return readStamped(p.w.c.waitFile(p.pr.N)) }
func (p *livePR) Fix() (Stamped, bool)         { return readStamped(p.w.c.fixFile(p.pr.N)) }
func (p *livePR) UpdateTries() (Stamped, bool) { return readStamped(p.w.c.triesFile(p.pr.N)) }

func (p *livePR) SpecVerified() (string, bool) {
	spec := specRef(p.w.c.Tracker, p.pr.Body)
	if spec == "" {
		return "", false
	}
	var bodies []string
	if p.w.c.Tracker == "github" {
		cs, err := pages[ghComment](p.w.gh, fmt.Sprintf("repos/%s/issues/%s/comments?per_page=100", p.w.c.Repo, strings.TrimPrefix(spec, "#")))
		if err != nil {
			return "", false
		}
		for _, c := range cs {
			if c.User.Login == p.w.c.Owner() {
				bodies = append(bodies, c.Body)
			}
		}
	} else {
		var out struct {
			Issue *struct {
				Comments struct {
					Nodes []struct {
						Body string
						User *struct{ IsMe bool }
					}
				}
			}
		}
		if p.w.lin.Query(`query($id: String!) { issue(id: $id) { comments(first: 100) { nodes { body user { isMe } } } } }`, map[string]any{"id": spec}, &out) != nil || out.Issue == nil {
			return "", false
		}
		for _, n := range out.Issue.Comments.Nodes {
			if n.User != nil && n.User.IsMe {
				bodies = append(bodies, n.Body)
			}
		}
	}
	var heads []string
	for _, b := range bodies {
		lines := strings.Split(b, "\n")
		heads = append(heads, strings.Join(lines[:min(5, len(lines))], " "))
	}
	return spec, specVerified(p.pr.SHA, heads)
}
