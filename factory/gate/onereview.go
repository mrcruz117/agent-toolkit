package main

import (
	"fmt"
	"slices"
	"strings"
)

const (
	fixedLabel = "fixed"
	needsFixed = "Reviewed once; fix it, then add the label fixed"
)

func (p PR) fixed() bool { return slices.Contains(p.Labels, fixedLabel) }

type Fixed struct {
	SHA    string
	Cancel string
}

func (p *livePR) LastVerdict() (string, bool) {
	rs, err := pages[ghReview](p.w.gh, fmt.Sprintf("repos/%s/pulls/%d/reviews?per_page=100", p.w.c.Repo, p.pr.N))
	if err != nil {
		return "", false
	}
	last := ""
	for _, r := range rs {
		v := strings.TrimSpace(verdictOf(r.Body))
		if r.User.Login == p.w.c.Bot() && strings.HasPrefix(r.Body, "**Codex review**") && (v == "VERDICT: PASS" || v == "VERDICT: FAIL") {
			last = max(last, r.SubmittedAt)
		}
	}
	return last, true
}

func (p *livePR) Fixed() (Fixed, bool) {
	repo := "repos/" + p.w.c.Repo
	var pr struct {
		Head   struct{ SHA string }
		Labels []struct{ Name string }
	}
	if p.w.gh.Do("GET", fmt.Sprintf("%s/pulls/%d", repo, p.pr.N), nil, &pr) != nil || pr.Head.SHA != p.pr.SHA ||
		!slices.Contains(pr.Labels, struct{ Name string }{fixedLabel}) {
		return Fixed{}, false
	}
	events, err := pages[struct {
		Event     string
		CreatedAt string `json:"created_at"`
		Label     struct{ Name string }
	}](p.w.gh, fmt.Sprintf("%s/issues/%d/events?per_page=100", repo, p.pr.N))
	reviewed, ok := p.LastVerdict()
	if err != nil || !ok {
		return Fixed{}, false
	}
	labeled := ""
	for _, e := range events {
		if e.Event == "labeled" && e.Label.Name == fixedLabel {
			labeled = max(labeled, e.CreatedAt)
		}
	}
	if labeled == "" {
		return Fixed{}, false
	}
	if labeled <= reviewed {
		return Fixed{Cancel: "it was added before the review ended"}, true
	}
	var pushes []struct {
		Timestamp, After string
		Actor            *struct{ Login string }
	}
	if p.w.gh.Do("GET", fmt.Sprintf("%s/activity?per_page=100&ref=refs/heads/%s", repo, p.pr.Head), nil, &pushes) != nil {
		return Fixed{}, false
	}
	at := Fixed{}
	for _, a := range pushes {
		if gate := a.Actor != nil && a.Actor.Login == p.w.c.Bot(); a.Timestamp >= labeled && !gate {
			return Fixed{Cancel: "something was pushed after it was added"}, true
		}
		if a.Timestamp < labeled && at.SHA == "" {
			at.SHA = a.After
		}
	}
	return at, at.SHA != ""
}

func needFix(c Config, pr PR, st Status) []Action {
	out := []Action{RemoveFile{c.bumpedFile(pr.N)}}
	if st.Desc == needsFixed || st.State == "failure" {
		return out
	}
	return append(out,
		SetStatus{pr.SHA, "error", needsFixed},
		Log{fmt.Sprintf("#%d waits for the label %s", pr.N, fixedLabel)})
}

func cancelFixed(c Config, pr PR, st Status, why string) []Action {
	return []Action{Try{
		Do: RemoveLabel{pr.N, fixedLabel},
		Then: append([]Action{
			Comment{pr.N, fmt.Sprintf("**Codex review** removed the label `%s`: %s. When every finding is fixed or answered and pushed, add it again.", fixedLabel, why)},
			Log{fmt.Sprintf("#%d label %s removed: %s", pr.N, fixedLabel, why)},
		}, needFix(c, pr, st)...),
	}}
}

func oneReviewNote(c Config) string {
	return fmt.Sprintf("This is the only review of this PR. Fix every finding, or dismiss it with proof in a PR comment. Push, and then add the label `%s`. The gate then runs `%s` on the PR combined with the newest `%s` and merges it if that passes. A push after the label cancels it.\n\n", fixedLabel, c.Check, c.Integration)
}
