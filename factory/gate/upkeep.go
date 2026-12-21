package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

type Issue struct {
	N      int
	Title  string
	URL    string
	NodeID string
	Body   string
	Labels []string
}

type IssueComment struct {
	ID   int64
	URL  string
	Body string
}

type LinearTeam struct {
	ID, HealthLabel, UpkeepIssue string
}

type LinearCreate struct {
	Team, Title, Description, Label string
}
type CloseIssue struct{ N int }
type OpenUpkeepIssue struct{ Body string }
type PinSwap struct{ Old, New string }

func (a LinearCreate) Key() string {
	return fmt.Sprintf("linear-create %s %q label=%s %q", a.Team, a.Title, a.Label, a.Description)
}
func (a CloseIssue) Key() string      { return fmt.Sprintf("close #%d", a.N) }
func (a OpenUpkeepIssue) Key() string { return "open-upkeep " + a.Body }
func (a PinSwap) Key() string         { return "pin-swap " + a.Old + " " + a.New }

func (c Config) upkeepSeen() string {
	return filepath.Join(c.Dir, fmt.Sprintf("upkeep-%s.last", c.Name))
}

func splitUpkeep(issues []Issue) (*Issue, []Issue) {
	var up *Issue
	var health []Issue
	for i, is := range issues {
		if is.Title == "upkeep" {
			if up == nil {
				up = &issues[i]
			}
			continue
		}
		for _, l := range is.Labels {
			if l == "health" {
				health = append(health, is)
				break
			}
		}
	}
	return up, health
}

type UpkeepFacts struct {
	Up       *Issue
	Health   []Issue
	New      []IssueComment
	Team     *LinearTeam
	Moved    map[int]bool
	MovedErr map[int]bool
}

func decideUpkeep(c Config, f UpkeepFacts) []Action {
	if len(f.Health) == 0 && len(f.New) == 0 {
		return nil
	}
	if f.Team == nil {
		return []Action{Log{"upkeep: no Linear team " + c.LinearTeam}}
	}
	var out []Action
	for _, h := range f.Health {
		if f.MovedErr[h.N] {
			continue
		}
		if f.Moved[h.N] {
			out = append(out, Try{Do: CloseIssue{h.N}, Else: []Action{Log{fmt.Sprintf("upkeep: #%d close failed", h.N)}}})
			continue
		}
		out = append(out, Try{
			Do: LinearCreate{f.Team.ID, h.Title, strings.TrimRight(h.Body, "\n") + "\n\nFrom GitHub: " + h.URL, f.Team.HealthLabel},
			Then: []Action{
				Try{Do: Comment{h.N, "Moved to Linear: [{id}]({url})"}, Else: []Action{Log{fmt.Sprintf("upkeep: #%d link comment failed", h.N)}}},
				Try{Do: CloseIssue{h.N},
					Then: []Action{Log{fmt.Sprintf("upkeep: #%d moved to {id}", h.N)}},
					Else: []Action{Log{fmt.Sprintf("upkeep: #%d moved to {id} but close failed", h.N)}}},
			},
			Else: []Action{Log{fmt.Sprintf("upkeep: #%d Linear create failed", h.N)}},
		})
	}
	if f.Team.UpkeepIssue == "" {
		if len(f.New) > 0 {
			out = append(out, Log{"upkeep: no Linear issue titled upkeep"})
		}
		return out
	}
	for _, cm := range f.New {
		out = append(out, Try{
			Do: LinearComment{f.Team.UpkeepIssue, strings.TrimRight(cm.Body, "\n") + "\n\nFrom GitHub: " + cm.URL},
			Then: []Action{
				WriteFile{c.upkeepSeen(), fmt.Sprintf("%d\n", cm.ID)},
				Log{fmt.Sprintf("upkeep: comment %d copied", cm.ID)},
			},
			Else: []Action{Log{fmt.Sprintf("upkeep: comment %d Linear copy failed", cm.ID)}, Stop{}},
		})
	}
	if len(f.New) == 0 {
		return out
	}
	return append(out, Try{
		Do: OpenUpkeepIssue{"Upkeep report for the next run goes here as one comment. Previous run: " + f.Up.URL},
		Then: []Action{
			Try{Do: PinSwap{f.Up.NodeID, "{node}"}, Else: []Action{Log{"upkeep: pin swap failed"}}},
			Try{Do: CloseIssue{f.Up.N}, Else: []Action{Log{fmt.Sprintf("upkeep: #%d close failed", f.Up.N)}}},
			Log{fmt.Sprintf("upkeep: #%d closed, fresh issue opened", f.Up.N)},
		},
		Else: []Action{Log{"upkeep: new issue failed"}},
	})
}

type ReportFacts struct {
	Started, Checked string
	Team             *LinearTeam
	Comments         int
	QueryFailed      bool
}

func reportDue(c Config, now time.Time, f ReportFacts) bool {
	if f.Started == "" || f.Checked == f.Started {
		return false
	}
	var t int64
	fmt.Sscan(f.Started, &t)
	return now.Unix()-t > int64(c.UpkeepReportWait/time.Second)
}

func decideReportCheck(c Config, now time.Time, f ReportFacts) []Action {
	if !reportDue(c, now, f) {
		return nil
	}
	var t int64
	fmt.Sscan(f.Started, &t)
	if f.QueryFailed || f.Team == nil {
		return []Action{Log{"upkeep: report check failed"}}
	}
	checked := WriteFile{filepath.Join(c.Dir, "upkeep", c.Name+".checked"), f.Started + "\n"}
	if f.Comments > 0 {
		return []Action{checked}
	}
	iso := time.Unix(t, 0).UTC().Format("2006-01-02T15:04:05Z")
	return []Action{Try{
		Do: LinearCreate{f.Team.ID, "upkeep: no report from the " + iso + " run",
			fmt.Sprintf("The daily upkeep run started at %s left no report on the upkeep issue. Mac-side log: ~/.factory/upkeep/%s-*.log. Check the Antigravity remote agent run.", iso, c.Name),
			f.Team.HealthLabel},
		Then: []Action{Log{"upkeep: no report from the " + iso + " run, alert filed"}, checked},
		Else: []Action{Log{"upkeep: missing-report alert failed"}},
	}}
}
