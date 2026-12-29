package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRenderStatus(t *testing.T) {
	var b strings.Builder
	renderStatus(&b, Config{Name: "lab", Repo: "o/lab"}, now, true, Hold{7, now.Add(20 * time.Minute), false},
		[]BuildRecord{{"TES-1", now.Unix() - 3900, "run1"}},
		map[string]BuildRecord{"TES-1": {"", now.Unix() - 300, "run2"}},
		[]prLine{
			{PR{N: 7, Base: "dev", Head: "gemini/tes-1", Labels: []string{"parked", "x", "hold-tests"}}, false, Status{"failure", now.Add(-26 * time.Hour), "FAIL"}, true},
			{PR{N: 8, Base: "dev", Head: "y"}, true, Status{State: "none"}, true},
			{PR{N: 9, Base: "main", Head: "dev"}, false, Status{}, false},
		})
	want := `lab (o/lab)
Gemini's cloud is paused; Gemini work waits
Merge tests are held by the label hold-tests on #7 until ` + now.Add(20*time.Minute).Local().Format("15:04 MST") + `

Builds without a PR yet:
  TES-1     started 1h05m ago, run run1; started again 5m ago, run run2

Open PRs:
  #7    dev <- gemini/tes-1: failure FAIL, 26h00m ago [parked, hold-tests]
  #8    dev <- y: none [draft]
  #9    main <- dev: status unreadable
`
	if b.String() != want {
		t.Errorf("got:\n%s", b.String())
	}
}

func TestWatchdogCauses(t *testing.T) {
	if c := watchdogCauses(now, now.Add(-5*time.Minute), true, now.Add(-2*time.Hour), true); len(c) != 0 {
		t.Errorf("healthy: %v", c)
	}
	c := watchdogCauses(now, now.Add(-6*time.Minute), true, time.Time{}, false)
	if len(c) != 1 || c[0][1] != "The last gate launch was 6m ago. Check the launchd job." {
		t.Errorf("late: %v", c)
	}
	if c := watchdogCauses(now, time.Time{}, false, time.Time{}, false); len(c) != 1 || c[0][1] != "No gate launch has been recorded." {
		t.Errorf("never: %v", c)
	}
}

func TestWatchdogPassesNotFinishing(t *testing.T) {
	c := watchdogCauses(now, now.Add(-time.Minute), true, now.Add(-121*time.Minute), true)
	if len(c) != 1 || c[0][0] != "no gate pass has finished for over 2 hours" {
		t.Errorf("got %v", c)
	}
}

func TestTokenFreshWallClock(t *testing.T) {
	at := time.Now()
	if !tokenFresh(at, at.Add(3000*time.Second)) || tokenFresh(at, at.Round(0).Add(3001*time.Second)) {
		t.Error("token age")
	}
}

func TestHeartbeatDuringLongPass(t *testing.T) {
	path := filepath.Join(t.TempDir(), "heartbeat-x")
	go keepBeating(path, 20*time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	st, err := os.Stat(path)
	if err != nil || time.Since(st.ModTime()) > time.Second {
		t.Fatalf("heartbeat not kept fresh: %v", err)
	}
}
