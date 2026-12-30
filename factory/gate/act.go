package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

type Runner struct {
	w       *World
	log     func(string)
	dry     bool
	record  func(string)
	review  func(Review) (ReviewResult, bool)
	catchUp func(CatchUp) (CatchUpResult, bool)
	vendor  Vendors
	lastErr string
	vars    map[string]string
	got     map[string]string
	updated bool
	relist  func() ([]PR, error)

	reviewsUntil time.Time
	chores       func()
	progress     func()
	line, tests  bool
	handOver     bool
	unlabeled    bool
	held         bool
	tested       bool
	mustReview   bool
}

func (r *Runner) run(as []Action) bool {
	for _, a := range as {
		if a = subst(a, r.vars); r.dry {
			if !r.dryStep(a) {
				return false
			}
			continue
		}
		ok, stop := r.do(a)
		if stop {
			return false
		}
		_ = ok
	}
	return true
}

func (r *Runner) dryStep(a Action) bool {
	switch a := a.(type) {
	case Land:
		r.record(a.Key())
		return r.run(decideLand(r.w.c, a, &livePR{w: r.w, pr: a.PR}))
	case Redispatch:
		r.record(a.Key())
		return r.run(decideRedispatch(r.w.c, r.w.now(), a.PR, a.Task, &livePR{w: r.w, pr: a.PR}, r.w.builderPrompt))
	case Stop:
		return false
	}
	r.record(a.Key())
	return true
}

func subst(a Action, vars map[string]string) Action {
	if len(vars) == 0 {
		return a
	}
	v := reflect.ValueOf(&a).Elem().Elem()
	cp := reflect.New(v.Type()).Elem()
	cp.Set(v)
	for i := 0; i < cp.NumField(); i++ {
		f := cp.Field(i)
		if f.Kind() == reflect.String && f.CanSet() {
			s := f.String()
			for k, val := range vars {
				s = strings.ReplaceAll(s, "{"+k+"}", val)
			}
			f.SetString(s)
		}
	}
	return cp.Interface().(Action)
}

func (r *Runner) fail(a Action, err error) bool {
	r.lastErr = err.Error()
	fmt.Fprintf(os.Stderr, "%s %s: %v\n", time.Now().UTC().Format(time.RFC3339), a.Key(), err)
	return false
}

func (r *Runner) do(a Action) (ok, stop bool) {
	c, gh := r.w.c, r.w.gh
	repo := "repos/" + c.Repo
	try := func(err error) bool {
		if err != nil {
			return r.fail(a, err)
		}
		return true
	}
	switch a := a.(type) {
	case Try:
		saved := r.vars
		defer func() { r.vars = saved }()
		r.got = nil
		ok, stop := r.do(subst(a.Do, saved))
		if stop {
			return false, true
		}
		next := a.Then
		if ok && r.got != nil {
			merged := map[string]string{}
			for k, v := range saved {
				merged[k] = v
			}
			for k, v := range r.got {
				merged[k] = v
			}
			r.vars = merged
		}
		if !ok {
			next = a.Else
		}
		r.got = nil
		return ok, !r.run(next)
	case Stop:
		return true, true
	case Log:
		r.log(a.Text)
		return true, false
	case SetStatus:
		return try(gh.Do("POST", fmt.Sprintf("%s/statuses/%s", repo, a.SHA), map[string]string{"state": a.State, "context": "codex-review", "description": a.Desc}, nil)), false
	case Comment:
		return try(gh.Do("POST", fmt.Sprintf("%s/issues/%d/comments", repo, a.N), map[string]string{"body": a.Body}, nil)), false
	case PostReview:
		return try(gh.Do("POST", fmt.Sprintf("%s/pulls/%d/reviews", repo, a.N), map[string]string{"event": "COMMENT", "body": a.Body}, nil)), false
	case AddLabel:
		return try(gh.Do("POST", fmt.Sprintf("%s/issues/%d/labels", repo, a.N), map[string][]string{"labels": {a.Label}}, nil)), false
	case RemoveLabel:
		ok := try(gh.Do("DELETE", fmt.Sprintf("%s/issues/%d/labels/%s", repo, a.N, a.Label), nil, nil))
		r.unlabeled = r.unlabeled || ok
		return ok, false
	case EnsureLabel:
		if gh.Do("GET", fmt.Sprintf("%s/labels/%s", repo, a.Name), nil, nil) == nil {
			return true, false
		}
		return try(gh.Do("POST", repo+"/labels", map[string]string{"name": a.Name, "description": a.Desc}, nil)), false
	case Merge:
		ok := try(gh.Do("PUT", fmt.Sprintf("%s/pulls/%d/merge", repo, a.N), map[string]string{"merge_method": a.Method, "sha": a.SHA}, nil))
		if ok {
			os.Remove(c.bumpedFile(a.N))
		}
		return ok, false
	case UpdateBranch:
		ok := try(gh.Do("PUT", fmt.Sprintf("%s/pulls/%d/update-branch", repo, a.N), map[string]string{"expected_head_sha": a.SHA}, nil))
		r.updated = r.updated || ok
		return ok, false
	case UpdateFailed:
		return true, !r.run(decideUpdateFailed(c, a.PR, r.lastErr, &livePR{w: r.w, pr: a.PR}))
	case ConflictIfUnmergeable:
		if (&livePR{w: r.w, pr: a.PR}).Mergeable() == "false" {
			return true, !r.run(conflict(c, a.PR))
		}
		return true, false
	case Land:
		if r.line && !r.tests && r.w.testingPR != 0 {
			as := decideLand(c, a, &livePR{w: r.w, pr: a.PR})
			if len(as) == 0 {
				return true, false
			}
			if _, merges := as[0].(Try); !merges {
				return true, !r.run(as)
			}
			r.log(fmt.Sprintf("#%d merge waits for #%d, which is being tested", a.PR.N, r.w.testingPR))
			r.handOver = true
			return true, !r.run([]Action{Stamp{c.bumpedFile(a.PR.N), a.PR.SHA}})
		}
		r.w.waitForAgain(a.PR.N, r.log)
		return true, !r.run(decideLand(c, a, &livePR{w: r.w, pr: a.PR}))
	case Redispatch:
		return true, !r.run(decideRedispatch(c, r.w.now(), a.PR, a.Task, &livePR{w: r.w, pr: a.PR}, r.w.builderPrompt))
	case DeleteHead:
		var pr struct {
			Head struct {
				Ref  string
				Repo *struct {
					FullName string `json:"full_name"`
				}
			}
		}
		if gh.Do("GET", fmt.Sprintf("%s/pulls/%d", repo, a.N), nil, &pr) != nil || pr.Head.Repo == nil || pr.Head.Repo.FullName != c.Repo {
			return true, false
		}
		if ref := pr.Head.Ref; ref != "" && ref != c.Integration && ref != c.Default {
			stacked, err := pages[struct{ Number int }](gh, fmt.Sprintf("%s/pulls?state=open&per_page=100&base=%s", repo, url.QueryEscape(ref)))
			for _, s := range stacked {
				if err = gh.Do("PATCH", fmt.Sprintf("%s/pulls/%d", repo, s.Number), map[string]string{"base": c.Integration}, nil); err != nil {
					break
				}
				r.log(fmt.Sprintf("#%d now based on %s (was %s)", s.Number, c.Integration, ref))
			}
			if err != nil {
				r.log(fmt.Sprintf("#%d branch %s kept: moving the PRs based on it failed", a.N, ref))
				return try(err), false
			}
			try(gh.Do("DELETE", fmt.Sprintf("%s/git/refs/heads/%s", repo, ref), nil, nil))
		}
		return true, false
	case SyncIntegration:
		var ref struct{ Object struct{ SHA string } }
		if gh.Do("GET", fmt.Sprintf("%s/git/ref/heads/%s", repo, c.Default), nil, &ref) != nil {
			return true, false
		}
		if try(gh.Do("PATCH", fmt.Sprintf("%s/git/refs/heads/%s", repo, c.Integration), map[string]any{"sha": ref.Object.SHA, "force": false}, nil)) {
			r.log(fmt.Sprintf("%s fast-forwarded to %s %s", c.Integration, c.Default, short(ref.Object.SHA)))
		} else {
			r.log(c.Integration + " fast-forward failed")
		}
		return true, false
	case CloseIssue:
		return try(gh.Do("PATCH", fmt.Sprintf("%s/issues/%d", repo, a.N), map[string]string{"state": "closed", "state_reason": "completed"}, nil)), false
	case OpenUpkeepIssue:
		var is struct {
			NodeID string `json:"node_id"`
		}
		if !try(gh.Do("POST", repo+"/issues", map[string]string{"title": "upkeep", "body": a.Body}, &is)) {
			return false, false
		}
		r.got = map[string]string{"node": is.NodeID}
		return true, false
	case PinSwap:
		var out struct {
			Errors []struct{ Message string }
		}
		err := gh.Do("POST", "graphql", map[string]any{
			"query":     `mutation($o: ID!, $n: ID!) { unpinIssue(input: {issueId: $o}) { issue { id } } pinIssue(input: {issueId: $n}) { issue { id } } }`,
			"variables": map[string]string{"o": a.Old, "n": a.New},
		}, &out)
		if err == nil && len(out.Errors) > 0 {
			err = fmt.Errorf("graphql: %s", out.Errors[0].Message)
		}
		return try(err), false
	case LinearMove:
		var out struct{ IssueUpdate struct{ Success bool } }
		err := r.w.lin.Query(`mutation($id: String!, $s: String!) { issueUpdate(id: $id, input: {stateId: $s}) { success } }`, map[string]any{"id": a.Ticket, "s": a.State}, &out)
		if err == nil && !out.IssueUpdate.Success {
			err = fmt.Errorf("issueUpdate not successful")
		}
		return try(err), false
	case LinearComment:
		var out struct{ CommentCreate struct{ Success bool } }
		err := r.w.lin.Query(`mutation($i: CommentCreateInput!) { commentCreate(input: $i) { success } }`, map[string]any{"i": map[string]string{"issueId": a.Ticket, "body": a.Body}}, &out)
		if err == nil && !out.CommentCreate.Success {
			err = fmt.Errorf("commentCreate not successful")
		}
		return try(err), false
	case LinearCreate:
		labels := []string{}
		if a.Label != "" {
			labels = append(labels, a.Label)
		}
		var out struct {
			IssueCreate struct {
				Issue *struct{ Identifier, URL string }
			}
		}
		err := r.w.lin.Query(`mutation($i: IssueCreateInput!) { issueCreate(input: $i) { issue { identifier url } } }`,
			map[string]any{"i": map[string]any{"teamId": a.Team, "title": a.Title, "description": a.Description, "labelIds": labels}}, &out)
		if err == nil && out.IssueCreate.Issue == nil {
			err = fmt.Errorf("issueCreate returned no issue")
		}
		if !try(err) {
			return false, false
		}
		r.got = map[string]string{"id": out.IssueCreate.Issue.Identifier, "url": out.IssueCreate.Issue.URL}
		return true, false
	case Stamp:
		return try(writeFile(a.Path, fmt.Sprintf("%s %d\n", a.SHA, r.w.now().Unix()))), false
	case WriteFile:
		return try(writeFile(a.Path, a.Body)), false
	case RecordBuild:
		return try(writeFile(a.Path, fmt.Sprintf("%d %s\n", r.w.now().Unix(), r.vars["run"]))), false
	case RemoveFile:
		os.Remove(a.Path)
		return true, false
	case Touch:
		now := time.Now()
		if err := os.Chtimes(a.Path, now, now); err != nil {
			return try(writeFile(a.Path, "")), false
		}
		return true, false
	case Dispatch:
		id, ok := r.vendor.dispatch(r, a)
		if ok {
			r.got = map[string]string{"run": id}
		}
		return ok, false
	case BuildFailed:
		return true, !r.run(decideBuildFailed(a, r.w.held(), r.w.lastErrLine(a.Ticket, a.Builder)))
	case Review:
		if r.line && r.tests {
			r.handOver = true
			if r.tested {
				return true, !r.run([]Action{SetStatus{a.PR.SHA, "error", "Re-review requested"}})
			}
			return true, false
		}
		if !r.reviewsUntil.IsZero() && time.Now().After(r.reviewsUntil) {
			r.log(fmt.Sprintf("#%d review waits for the next pass", a.PR.N))
			return true, !r.run([]Action{SetStatus{a.PR.SHA, "error", "Re-review requested"}})
		}
		res, ok := r.review(a)
		if !ok {
			return false, false
		}
		r.mustReview = false
		if res.Running {
			return true, !r.run(afterReview(c, a, res))
		}
		v := verdictOf(res.Answer)
		bad := v != "VERDICT: PASS" && v != "VERDICT: FAIL"
		detail := fmt.Sprintf("#%d round %d, thread %s: %q", a.PR.N, a.Round, orNone(res.Thread), v)
		if bad {
			r.w.alerts.surprise("Codex review ended without a verdict", detail)
		}
		r.w.alerts.outcome("review", bad, detail)
		os.Remove(c.bumpedFile(a.PR.N))
		return true, !r.run(afterReview(c, a, res))
	case CatchUp:
		if r.line && !r.tests {
			if r.mustReview && c.OneReview {
				return true, true
			}
			if r.mustReview {
				return true, !r.run([]Action{Review{a.PR, a.Ticket, a.Round}})
			}
			r.handOver = true
			return true, !r.run([]Action{Stamp{c.bumpedFile(a.PR.N), a.PR.SHA}})
		}
		if r.w.testsHeld(r.log) {
			r.held = true
			return true, true
		}
		r.tested = true
		res, ok := r.catchUp(a)
		if !ok {
			return false, false
		}
		if a.Fixed && res.Review == "" && !res.Failed {
			if at, ok := (&livePR{w: r.w, pr: a.PR}).Fixed(); !ok || at.Cancel != "" {
				r.log(fmt.Sprintf("#%d tests pass, but the label %s no longer holds", a.PR.N, fixedLabel))
				return true, !r.run(needFix(c, a.PR, Status{}))
			}
		}
		if res.Review == "" || c.OneReview || a.first() {
			os.Remove(c.bumpedFile(a.PR.N))
		}
		return true, !r.run(afterCatchUp(c, a, res))
	case StartArchive:
		return r.vendor.startArchive() == nil, false
	case Outcome:
		r.w.alerts.outcome(a.Kind, a.Bad, a.Detail)
		return true, false
	case RunGeminiWaiting:
		r.vendor.geminiWaiting()
		return true, false
	}
	return r.fail(a, fmt.Errorf("unknown action")), false
}

func writeFile(path, body string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(body), 0o644)
}
