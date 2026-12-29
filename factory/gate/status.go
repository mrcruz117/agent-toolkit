package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func ago(now time.Time, at time.Time) string {
	d := now.Sub(at).Round(time.Minute)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh%02dm ago", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

type prLine struct {
	PR     PR
	Draft  bool
	Status Status
	OK     bool
}

func renderStatus(out io.Writer, c Config, now time.Time, held bool, hold Hold, builds []BuildRecord, retries map[string]BuildRecord, prs []prLine) {
	fmt.Fprintf(out, "%s (%s)\n", c.Name, c.Repo)
	if held {
		fmt.Fprintln(out, "Gemini's cloud is paused; Gemini work waits")
	}
	if hold.N > 0 {
		fmt.Fprintf(out, "Merge tests are held by the label %s on #%d until %s\n", holdLabel, hold.N, hold.Until.Local().Format("15:04 MST"))
	}
	fmt.Fprintln(out, "\nBuilds without a PR yet:")
	if len(builds) == 0 {
		fmt.Fprintln(out, "  none")
	}
	for _, b := range builds {
		line := fmt.Sprintf("  %-9s started %s, run %s", b.Ticket, ago(now, time.Unix(b.At, 0)), b.Run)
		if r, ok := retries[b.Ticket]; ok {
			line += fmt.Sprintf("; started again %s, run %s", ago(now, time.Unix(r.At, 0)), r.Run)
		}
		fmt.Fprintln(out, line)
	}
	fmt.Fprintln(out, "\nOpen PRs:")
	if len(prs) == 0 {
		fmt.Fprintln(out, "  none")
	}
	for _, p := range prs {
		state := "status unreadable"
		if p.OK {
			state = p.Status.State
			if p.Status.Desc != "" {
				state += " " + p.Status.Desc
			}
			if !p.Status.At.IsZero() {
				state += ", " + ago(now, p.Status.At)
			}
		}
		var tags []string
		if p.Draft {
			tags = append(tags, "draft")
		}
		for _, l := range p.PR.Labels {
			if l == "parked" || l == "owner-approve" || l == "rereview" || l == "next" || l == holdLabel {
				tags = append(tags, l)
			}
		}
		tag := ""
		if len(tags) > 0 {
			tag = " [" + strings.Join(tags, ", ") + "]"
		}
		fmt.Fprintf(out, "  #%-4d %s <- %s: %s%s\n", p.PR.N, p.PR.Base, p.PR.Head, state, tag)
	}
}

func (w *World) allOpenPRs() ([]prLine, error) {
	type ghPR struct {
		Number int
		Draft  bool
		Head   struct{ SHA, Ref string }
		Base   struct{ Ref string }
		Labels []struct{ Name string }
	}
	raw, err := pages[ghPR](w.gh, fmt.Sprintf("repos/%s/pulls?state=open&per_page=100", w.c.Repo))
	if err != nil {
		return nil, err
	}
	var out []prLine
	for _, p := range raw {
		pr := PR{N: p.Number, SHA: p.Head.SHA, Base: p.Base.Ref, Head: p.Head.Ref}
		for _, l := range p.Labels {
			pr.Labels = append(pr.Labels, l.Name)
		}
		st, ok := (&livePR{w: w, pr: pr}).Status()
		out = append(out, prLine{pr, p.Draft, st, ok})
	}
	return out, nil
}

func showStatus(w *World) error {
	prs, err := w.allOpenPRs()
	if err != nil {
		return err
	}
	builds := w.builds()
	retries := map[string]BuildRecord{}
	for _, b := range builds {
		if r, ok := readBuild(w.c.retryFile(b.Ticket)); ok {
			retries[b.Ticket] = r
		}
	}
	hold, _ := lastHold(w.holds())
	renderStatus(os.Stdout, w.c, w.now(), w.c.GeminiLocal && w.held() || !w.c.GeminiLocal && w.cloudHeld(), hold, builds, retries, prs)
	return nil
}

func heartbeatPath(dir, name string) string { return filepath.Join(dir, "heartbeat-"+name) }

func donePath(dir, name string) string { return filepath.Join(dir, "pass-done-"+name) }

func watchdogCauses(now time.Time, beat time.Time, hasBeat bool, done time.Time, hasDone bool) [][2]string {
	var out [][2]string
	if !hasBeat || now.Sub(beat) > 5*time.Minute {
		detail := "No gate launch has been recorded."
		if hasBeat {
			detail = fmt.Sprintf("The last gate launch was %s. Check the launchd job.", ago(now, beat))
		}
		out = append(out, [2]string{"the gate has not run for over 5 minutes", detail})
	}
	if hasDone && now.Sub(done) > 2*time.Hour {
		out = append(out, [2]string{"no gate pass has finished for over 2 hours", fmt.Sprintf("The last pass finished %s. Passes start but crash or hang; check factory-<name>.err.", ago(now, done))})
	}
	return out
}

func watchdog(dir string) {
	stamp := filepath.Join(dir, "watchdog-last")
	awake := false
	if st, err := os.Stat(stamp); err == nil && time.Since(st.ModTime()) < 6*time.Minute {
		awake = true
	}
	writeFile(stamp, fmt.Sprintf("%d\n", time.Now().Unix()))
	if !awake {
		return
	}
	links, _ := filepath.Glob(filepath.Join(dir, "gate-*"))
	for _, link := range links {
		if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
			continue
		}
		name := strings.TrimPrefix(filepath.Base(link), "gate-")
		if name == "watchdog" {
			continue
		}
		c, err := loadConfig(dir, "", name)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		now := time.Now()
		var beat time.Time
		bs, berr := os.Stat(heartbeatPath(dir, name))
		if berr == nil {
			beat = bs.ModTime()
		}
		path := filepath.Join(dir, "alerts-watchdog-"+name+".json")
		prev, _ := os.ReadFile(path)
		a := newAlerts(prev)
		var done time.Time
		ds, derr := os.Stat(donePath(dir, name))
		if derr == nil {
			done = ds.ModTime()
		}
		for _, cs := range watchdogCauses(now, beat, berr == nil, done, derr == nil) {
			a.surprise(cs[0], cs[1])
		}
		due := a.due(now)
		if len(due) == 0 {
			a.save(path)
			continue
		}
		lin := newLinear("https://api.linear.app/graphql", c.LinearKey)
		var gh *GitHub
		ts := &tokenSource{c: c}
		if ts.refresh() == nil {
			gh = newGitHub(githubAPI, func() string { return ts.tok })
		}
		for _, d := range due {
			if postAlert(c, lin, gh, d[0], d[1]) {
				a.sent(d[0], now)
			}
		}
		a.save(path)
	}
}
