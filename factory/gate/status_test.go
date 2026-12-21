package main

import (
	"strings"
	"testing"
	"time"
)

func TestRenderStatus(t *testing.T) {
	var b strings.Builder
	renderStatus(&b, Config{Name: "lab", Repo: "o/lab"}, now, true,
		[]BuildRecord{{"TES-1", now.Unix() - 3900, "run1"}},
		map[string]BuildRecord{"TES-1": {"", now.Unix() - 300, "run2"}},
		[]prLine{
			{PR{N: 7, Base: "dev", Head: "gemini/tes-1", Labels: []string{"parked", "x"}}, false, Status{"failure", now.Add(-26 * time.Hour), "FAIL"}, true},
			{PR{N: 8, Base: "dev", Head: "y"}, true, Status{State: "none"}, true},
			{PR{N: 9, Base: "main", Head: "dev"}, false, Status{}, false},
		})
	want := `lab (o/lab)
Gemini cloud time used up; Gemini work waits

Builds without a PR yet:
  TES-1     started 1h05m ago, run run1; started again 5m ago, run run2

Open PRs:
  #7    dev <- gemini/tes-1: failure FAIL, 26h00m ago [parked]
  #8    dev <- y: none [draft]
  #9    main <- dev: status unreadable
`
	if b.String() != want {
		t.Errorf("got:\n%s", b.String())
	}
}

func TestWatchdogCauses(t *testing.T) {
	if c := watchdogCauses(now, now.Add(-5*time.Minute), now.Add(-3*time.Hour), true, true); len(c) != 0 {
		t.Errorf("healthy: %v", c)
	}
	c := watchdogCauses(now, now.Add(-6*time.Minute), now.Add(-181*time.Minute), true, true)
	if len(c) != 2 || c[0][1] != "The last gate launch was 6m ago. Check the launchd job." {
		t.Errorf("both: %v", c)
	}
	if c := watchdogCauses(now, time.Time{}, time.Time{}, false, false); len(c) != 1 || c[0][1] != "No gate launch has been recorded." {
		t.Errorf("never: %v", c)
	}
}
