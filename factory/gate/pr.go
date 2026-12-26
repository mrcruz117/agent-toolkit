package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

type PR struct {
	N      int
	SHA    string
	Base   string
	Head   string
	Labels []string
	Body   string
}

func (p PR) next() bool { return slices.Contains(p.Labels, "next") }

type Status struct {
	State string
	At    time.Time
	Desc  string
}

type Stamped struct {
	SHA string
	At  int64
	N   int
}

type PRFacts interface {
	Status() (Status, bool)
	VerifyStatus() (Status, bool)
	Files() ([]string, bool)
	MergeBase() (string, bool)
	Behind() (int, bool)
	PassedBefore() string
	LastVerdict() (string, bool)
	Fixed() (Fixed, bool)
	FactoryBlock(file, ref string) string
	Ticket() (string, bool)
	FailRounds() (int, bool)
	Builder(ticket string) (string, bool)
	StuckSince(at time.Time) (string, bool)
	OwnerApproved() bool
	Mergeable() string
	Held() bool
	Wait() (Stamped, bool)
	Fix() (Stamped, bool)
	UpdateTries() (Stamped, bool)
	SpecVerified() (string, bool)
}

var (
	protected = regexp.MustCompile(`^(\.claude/skills/|\.agents/skills/)`)
	workflows = regexp.MustCompile(`^\.github/workflows/`)
	blockFile = regexp.MustCompile(`^(AGENTS|CLAUDE)\.md$`)
)

func (c Config) runs(name string) string { return filepath.Join(c.Dir, "runs", name) }
func (c Config) waitFile(n int) string   { return c.runs(fmt.Sprintf("%s-pr%d.wait", c.Name, n)) }
func (c Config) fixFile(n int) string    { return c.runs(fmt.Sprintf("%s-pr%d.fix", c.Name, n)) }
func (c Config) bumpedFile(n int) string { return c.runs(fmt.Sprintf("%s-pr%d.bumped", c.Name, n)) }
func (c Config) bumped(n int) bool       { _, ok := readStamped(c.bumpedFile(n)); return ok }
func (c Config) cutFile(n int) string    { return c.runs(fmt.Sprintf("%s-pr%d.cut", c.Name, n)) }
func (c Config) triesFile(n int) string {
	return filepath.Join(c.Dir, fmt.Sprintf("factory-%s.update-%d", c.Name, n))
}

func ageSec(now, at time.Time) int64 { return now.Unix() - at.Unix() }
func older(now, at time.Time, d time.Duration) bool {
	return ageSec(now, at) > int64(d/time.Second)
}

func decidePR(c Config, now time.Time, pr PR, f PRFacts) []Action {
	if slices.Contains(pr.Labels, "rereview") {
		f = rereviewed{f, Status{"error", now, "Re-review requested"}}
		return []Action{Try{
			Do: RemoveLabel{pr.N, "rereview"},
			Then: append([]Action{
				RemoveFile{c.cutFile(pr.N)},
				SetStatus{pr.SHA, "error", "Re-review requested"},
				Log{fmt.Sprintf("#%d re-review requested", pr.N)},
			}, decideBase(c, now, pr, f)...),
		}}
	}
	return decideBase(c, now, pr, f)
}

type rereviewed struct {
	PRFacts
	st Status
}

func (r rereviewed) Status() (Status, bool) { return r.st, true }

func decideBase(c Config, now time.Time, pr PR, f PRFacts) []Action {
	switch pr.Base {
	case c.Integration:
		return decideFeature(c, now, pr, f)
	case c.Default:
		return decidePromotion(c, pr, f)
	}
	return nil
}

func decideFeature(c Config, now time.Time, pr PR, f PRFacts) []Action {
	st, ok := f.Status()
	if !ok {
		return nil
	}
	var out []Action
	switch st.State {
	case "success":
		return []Action{Land{pr, false, strings.HasPrefix(st.Desc, testsPassed)}}
	case "failure":
		if st.Desc == "FAIL" && c.OneReview && pr.fixed() {
			break
		}
		if st.Desc == "FAIL" {
			if park := parkIfSpent(c, pr, f); park != nil {
				return park
			}
		}
		return stalledFix(c, now, pr, st, f)
	case "error":
		switch st.Desc {
		case "Merge conflict":
			return stalledFix(c, now, pr, st, f)
		case "Re-review requested":
		case needsFixed:
			if c.OneReview && !pr.fixed() {
				return nil
			}
		case "No linked ticket":
			if _, ok := f.Ticket(); !ok {
				return nil
			}
		default:
			if !older(now, st.At, c.ErrorRetry) {
				return nil
			}
		}
		out = append(out, Log{fmt.Sprintf("#%d retry after error", pr.N)})
	case "pending":
		if !older(now, st.At, c.StalePending) {
			return nil
		}
		out = append(out, Log{fmt.Sprintf("#%d stale pending", pr.N)})
	}
	return append(out, reviewPath(c, pr, st, f)...)
}

func reviewPath(c Config, pr PR, st Status, f PRFacts) []Action {
	var fixed Fixed
	if c.OneReview {
		reviewed, ok := f.LastVerdict()
		if !ok {
			return nil
		}
		if reviewed != "" {
			passed := st.Desc != "Re-review requested" && st.Desc != needsFixed && f.PassedBefore() != ""
			if !passed && !pr.fixed() {
				return needFix(c, pr, st)
			}
			if pr.fixed() {
				fixed, ok = f.Fixed()
			}
			switch {
			case passed && (!ok || fixed.Cancel != ""):
				fixed = Fixed{}
			case !ok:
				return nil
			case fixed.Cancel != "":
				return cancelFixed(c, pr, st, fixed.Cancel)
			}
		}
	}
	files, ok := f.Files()
	if !ok {
		return nil
	}
	if slices.ContainsFunc(files, protected.MatchString) {
		return []Action{
			SetStatus{pr.SHA, "failure", "Touches protected paths"},
			Comment{pr.N, "**Codex review** skipped: this PR touches skills. Only the owner changes those, through setup.sh."},
			Log{fmt.Sprintf("#%d protected paths", pr.N)},
		}
	}
	base, ok := f.MergeBase()
	if !ok {
		return nil
	}
	for _, file := range files {
		if !blockFile.MatchString(file) || f.FactoryBlock(file, base) == f.FactoryBlock(file, pr.SHA) {
			continue
		}
		return []Action{
			SetStatus{pr.SHA, "failure", "Changes the factory block"},
			Comment{pr.N, fmt.Sprintf("**Codex review** skipped: this PR changes the factory block in %s. Only setup.sh changes the factory block.", file)},
			Log{fmt.Sprintf("#%d factory block changed", pr.N)},
		}
	}
	ticket, ok := f.Ticket()
	if !ok {
		if st.Desc == "No linked ticket" {
			return nil
		}
		return []Action{
			SetStatus{pr.SHA, "error", "No linked ticket"},
			Comment{pr.N, "**Codex review** skipped: no linked ticket. Add `Ticket: <issue>` to the PR body."},
			Log{fmt.Sprintf("#%d no ticket", pr.N)},
		}
	}
	if behind, _ := f.Behind(); behind > 0 {
		return updateBranch(c, pr, behind)
	}
	out := []Action{RemoveFile{c.triesFile(pr.N)}}
	if park := parkIfSpent(c, pr, f); park != nil {
		return append(out, park...)
	}
	rounds, ok := f.FailRounds()
	if !ok {
		return out
	}
	if fixed.SHA != "" {
		return append(out, CatchUp{pr, fixed.SHA, ticket, rounds + 1, true})
	}
	if (c.CatchUp || c.OneReview) && st.Desc != "Re-review requested" {
		if passed := f.PassedBefore(); passed != "" {
			return append(out, CatchUp{pr, passed, ticket, rounds + 1, false})
		}
	}
	return append(out, Review{pr, ticket, rounds + 1})
}

func updateBranch(c Config, pr PR, behind int) []Action {
	return []Action{Try{
		Do: UpdateBranch{pr.N, pr.SHA},
		Then: []Action{
			RemoveFile{c.triesFile(pr.N)},
			Log{fmt.Sprintf("#%d updated from %s (was %d behind)", pr.N, c.Integration, behind)},
		},
		Else: []Action{UpdateFailed{PR: pr}},
	}}
}

func decideUpdateFailed(c Config, pr PR, errText string, f PRFacts) []Action {
	if strings.Contains(errText, "merge conflict") || f.Mergeable() == "false" {
		return append([]Action{RemoveFile{c.triesFile(pr.N)}}, conflict(c, pr)...)
	}
	k := 1
	if prev, ok := f.UpdateTries(); ok && prev.SHA == pr.SHA {
		k = prev.N + 1
	}
	out := []Action{
		WriteFile{c.triesFile(pr.N), fmt.Sprintf("%s %d\n", pr.SHA, k)},
		Log{fmt.Sprintf("#%d update from %s failed (%d): %s", pr.N, c.Integration, k, strings.ReplaceAll(errText, "\n", " "))},
	}
	if k >= 3 {
		out = append(out, SetStatus{pr.SHA, "error", fmt.Sprintf("Cannot update from %s; see the gate log", c.Integration)})
	}
	return out
}

func parkIfSpent(c Config, pr PR, f PRFacts) []Action {
	rounds, ok := f.FailRounds()
	if !ok || rounds < c.MaxRounds || c.OneReview {
		return nil
	}
	return []Action{
		AddLabel{pr.N, "parked"},
		Comment{pr.N, fmt.Sprintf("**Codex review** stopped after %d failed rounds. Labelled parked. Stop working on this PR and report to the coordinator, who resolves it and removes the label.", rounds)},
		Log{fmt.Sprintf("#%d parked after %d", pr.N, rounds)},
	}
}

func builderOf(pr PR, f PRFacts) (string, string, bool) {
	t, ok := f.Ticket()
	if !ok {
		return "", "", false
	}
	v, ok := f.Builder(t)
	return t, v, ok
}

func stalledFix(c Config, now time.Time, pr PR, st Status, f PRFacts) []Action {
	if !strings.HasPrefix(pr.Head, "gemini/") && !strings.HasPrefix(pr.Head, "codex/") {
		return nil
	}
	_, v, ok := builderOf(pr, f)
	if !ok || v == "gemini" && f.Held() {
		return nil
	}
	stuck, ok := f.StuckSince(st.At)
	if !ok {
		return nil
	}
	if stuck != "" {
		return []Action{
			AddLabel{pr.N, "parked"},
			Comment{pr.N, fmt.Sprintf("**Codex review** stopped: the %s builder says only a human can unblock it (%s). Labelled parked for the coordinator.", v, stuck)},
			Log{fmt.Sprintf("#%d parked: %s builder stuck", pr.N, v)},
			RemoveFile{c.waitFile(pr.N)},
		}
	}
	if !older(now, st.At, c.BuilderTimeout) {
		return nil
	}
	if rounds, ok := f.FailRounds(); !ok || rounds >= c.MaxRounds {
		return nil
	}
	prev, _ := f.Wait()
	if prev.SHA != pr.SHA {
		return []Action{
			Stamp{c.waitFile(pr.N), pr.SHA},
			Log{fmt.Sprintf("#%d %s fix run did not push in time, re-dispatching", pr.N, v)},
			Redispatch{pr, fmt.Sprintf("The previous fix run did not push within the time limit. If the branch conflicts with %s, merge origin/%s and resolve it. Fix each finding in the latest Codex review. Avoid commands that wait on stdin; give long checks a timeout.", c.Integration, c.Integration)},
		}
	}
	if now.Unix()-prev.At > int64(c.BuilderTimeout/time.Second) {
		return []Action{
			AddLabel{pr.N, "parked"},
			Comment{pr.N, fmt.Sprintf("**Codex review** stopped: the %s fix run did not push within %d minutes, twice. Labelled parked for the coordinator.", v, int(c.BuilderTimeout/time.Minute))},
			Log{fmt.Sprintf("#%d parked: %s fix run never pushed", pr.N, v)},
			RemoveFile{c.waitFile(pr.N)},
		}
	}
	return nil
}

type Dispatch struct {
	Builder, Ticket, What string
	Prompt                string
}

func (a Dispatch) Key() string { return fmt.Sprintf("dispatch %s %s %s", a.Builder, a.Ticket, a.What) }

func decideRedispatch(c Config, now time.Time, pr PR, task string, f PRFacts, prompt func(t, v, task string) string) []Action {
	t, v, ok := builderOf(pr, f)
	if !ok {
		return nil
	}
	if v == "gemini" && f.Held() {
		return []Action{Log{fmt.Sprintf("#%d gemini fix waits for the daily cloud time reset", pr.N)}}
	}
	if prev, ok := f.Fix(); ok && prev.SHA == pr.SHA && now.Unix()-prev.At < int64(c.BuilderTimeout/time.Second) {
		return []Action{Log{fmt.Sprintf("#%d %s fix run already started on %s; not starting another", pr.N, v, short(pr.SHA))}}
	}
	full := fmt.Sprintf("Task: PR #%d on branch %s. %s Push to %s; do not open a new PR.", pr.N, pr.Head, task, pr.Head)
	return []Action{Try{
		Do:   Dispatch{v, t, fmt.Sprintf("#%d fix", pr.N), prompt(t, v, full)},
		Then: []Action{Stamp{c.fixFile(pr.N), pr.SHA}},
	}}
}

func conflict(c Config, pr PR) []Action {
	return []Action{
		SetStatus{pr.SHA, "error", "Merge conflict"},
		Comment{pr.N, fmt.Sprintf("**Codex review** waiting: this branch conflicts with `%s`. Merge `%s` into it, resolve the conflicts, and push.", c.Integration, c.Integration)},
		Log{fmt.Sprintf("#%d merge conflict with %s", pr.N, c.Integration)},
		Redispatch{pr, fmt.Sprintf("It conflicts with %s. Merge origin/%s into it, resolve the conflicts, and re-run the checks.", c.Integration, c.Integration)},
	}
}

func decideLand(c Config, a Land, f PRFacts) []Action {
	pr := a.PR
	files, _ := f.Files()
	if slices.ContainsFunc(files, workflows.MatchString) && !f.OwnerApproved() {
		if !a.Ask {
			return nil
		}
		return []Action{
			EnsureLabel{"owner-approve", "Workflow change: owner approves before merge"},
			AddLabel{pr.N, "owner-approve"},
			Comment{pr.N, fmt.Sprintf("**Codex review** passed. Workflow changes need the owner's approval: @%s, approve this PR to merge it.", c.Owner())},
			Log{fmt.Sprintf("#%d awaiting owner approval", pr.N)},
		}
	}
	if c.ReviewsAtOnce > 1 {
		behind, ok := f.Behind()
		if !ok {
			return nil
		}
		if behind > 0 {
			up := updateBranch(c, pr, behind)
			try := up[0].(Try)
			try.Then = append(try.Then, Stamp{c.bumpedFile(pr.N), pr.SHA})
			return []Action{try}
		}
	}
	if c.CatchUp && !a.Tested {
		ticket, hasTicket := f.Ticket()
		rounds, ok := f.FailRounds()
		if !hasTicket || !ok {
			return nil
		}
		return []Action{CatchUp{pr, pr.SHA, ticket, rounds + 1, false}}
	}
	return []Action{Try{
		Do: Merge{pr.N, pr.SHA, "squash"},
		Then: []Action{
			Log{fmt.Sprintf("#%d merged (squash) %s", pr.N, short(pr.SHA))},
			Touch{filepath.Join(c.Dir, "archive-due")},
			DeleteHead{pr.N},
		},
		Else: []Action{
			Log{fmt.Sprintf("#%d merge failed %s", pr.N, short(pr.SHA))},
			ConflictIfUnmergeable{pr},
		},
	}}
}

func decidePromotion(c Config, pr PR, f PRFacts) []Action {
	if pr.Head != c.Integration {
		return nil
	}
	var out []Action
	if v, _ := f.VerifyStatus(); v.State != "success" {
		spec, ok := f.SpecVerified()
		if !ok {
			return nil
		}
		out = append(out, Log{fmt.Sprintf("#%d verified via spec %s comment", pr.N, spec)})
	}
	if st, _ := f.Status(); st.State != "success" {
		out = append(out, SetStatus{pr.SHA, "success", "Verified feature; promoting"})
	}
	return append(out, Try{
		Do: Merge{pr.N, pr.SHA, "merge"},
		Then: []Action{
			Log{fmt.Sprintf("#%d merged (merge) %s", pr.N, short(pr.SHA))},
			Touch{filepath.Join(c.Dir, "archive-due")},
			SyncIntegration{},
		},
		Else: []Action{Log{fmt.Sprintf("#%d merge failed %s", pr.N, short(pr.SHA))}},
	})
}

var verifyLine = regexp.MustCompile(`^(#+ +|\*\*)?Verify: PASS`)

func specVerified(sha string, heads []string) bool {
	hit := regexp.MustCompile(`(^|[^0-9a-f])` + regexp.QuoteMeta(short(sha)))
	for _, h := range heads {
		if verifyLine.MatchString(h) && hit.MatchString(h) {
			return true
		}
	}
	return false
}

func factoryBlock(text string) string {
	var out []string
	in := false
	for _, line := range strings.Split(text, "\n") {
		if !in && strings.Contains(line, "<!-- factory:start -->") {
			in = true
			out = append(out, line)
			continue
		}
		if in {
			out = append(out, line)
			if strings.Contains(line, "<!-- factory:end -->") {
				in = false
			}
		}
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}
