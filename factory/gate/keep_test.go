package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKeep(t *testing.T) {
	l := &lab{t: t, dir: t.TempDir()}
	l.git("init", "-q", "-b", "dev")
	l.git("commit", "-q", "--allow-empty", "-m", "start")
	l.commit("dev", ".gitignore", "cache/\n")
	l.commit("dev", "a.import", "small\n")
	l.git("checkout", "-q", "-b", "pr")
	c := cfg
	c.Dir, c.Keep = t.TempDir(), []string{"cache/made"}
	c.KeepKey = "git ls-files -s '*.import'"
	kept := filepath.Join(c.keepDir(), "files", "cache", "made", "runs")
	n := 0
	run := func(check string) CatchUpResult {
		t.Helper()
		n++
		l.commit("pr", "pr.txt", fmt.Sprint(n))
		sha := l.git("rev-parse", "pr")
		c.Check = check
		return catchUp(c, l.dir, "", CatchUp{PR: PR{N: 1, SHA: sha}, Passed: sha})
	}
	const add = "mkdir -p cache/made && echo x >> cache/made/runs"
	want := func(what string, res CatchUpResult, runs int, note string) {
		t.Helper()
		b, _ := os.ReadFile(kept)
		if got := strings.Count(string(b), "x"); got != runs || !strings.Contains(strings.Join(res.Notes, "\n"), note) || note == "" && len(res.Notes) > 0 {
			t.Fatalf("%s: kept %d runs, want %d; notes %q, review %q", what, got, runs, res.Notes, res.Review)
		}
	}
	want("first", run(add), 1, "nothing is kept yet")
	want("second finds it", run("grep -q x cache/made/runs && "+add), 2, "")
	failed := run(add + "; exit 1")
	want("failed", failed, 2, "")
	if !failed.Failed {
		t.Error("not failed")
	}
	old := catchUpLimit
	catchUpLimit = time.Second
	hung := run(add + "; sleep 60")
	catchUpLimit = old
	want("hung", hung, 2, "")
	if !hung.Hung {
		t.Error("not hung")
	}

	l.commit("pr", "b.import", "new\n")
	want("a new line in the key", run(add), 3, "")
	l.commit("pr", "a.import", "large\n")
	want("a changed line in the key", run("[ ! -e cache ] && "+add), 1, "changed since")
	want("kept again", run(add), 2, "")
	l.git("rm", "-q", "b.import")
	want("a line gone from the key", run("[ ! -e cache ] && "+add), 1, "changed since")

	began := readTrim(filepath.Join(c.keepDir(), "since"))
	writeFile(filepath.Join(c.keepDir(), "since"), fmt.Sprint(time.Now().Add(-keepFor+time.Hour).Unix()))
	want("almost 7 days", run(add), 2, "")
	if now := readTrim(filepath.Join(c.keepDir(), "since")); now >= began {
		t.Errorf("a run that took the files over made them young again: %s", now)
	}
	writeFile(filepath.Join(c.keepDir(), "since"), fmt.Sprint(time.Now().Add(-keepFor).Unix()))
	want("7 days", run("[ ! -e cache ] && "+add), 1, "7 days old")

	os.RemoveAll(filepath.Join(c.keepDir(), "files"))
	want("damaged", run("[ ! -e cache ] && "+add), 1, "not among the kept files")
	os.Rename(c.keepDir(), c.keepDir()+".old")
	want("stopped while replacing", run("[ ! -e cache ] && "+add), 1, "nothing is kept yet")
	want("no folder left", run("rm -r cache"), 1, "the tests left no folder")

	c.KeepKey = "echo half; false"
	want("no key", run("[ ! -e cache ] && "+add), 1, "KEEP_KEY gave no answer")
	c.KeepKey = "git ls-files -s '*.import'"
	for _, p := range []string{"/tmp", "../x", "cache/../..", ".", "src", ".git"} {
		c.Keep = []string{p}
		want("refused "+p, run("[ ! -e cache ]"), 1, "KEEP refused "+p)
	}
	c.Keep = nil
	want("switched off", run("[ ! -e cache ] && "+add), 1, "")
	if left, _ := filepath.Glob(filepath.Join(c.Dir, "catchup", "*")); len(left) != 2 {
		t.Errorf("left behind: %v", left)
	}
}

func TestKeepNeedsAKey(t *testing.T) {
	dir := t.TempDir()
	base := "REPO=o/r\nINTEGRATION=dev\nDEFAULT=main\nAPP_ID=1\nCODEX_ENV=e\nAPP_SLUG=s\nKEEP=\"a b/c\"\n"
	writeFile(filepath.Join(dir, "x.env"), base)
	if _, err := loadConfig(dir, "", "x"); err == nil {
		t.Error("KEEP without KEEP_KEY")
	}
	writeFile(filepath.Join(dir, "x.env"), base+"KEEP_KEY=\"tool --version; git ls-files -s '*.import'\"\n")
	c, err := loadConfig(dir, "", "x")
	if err != nil || len(c.Keep) != 2 || c.KeepKey != "tool --version; git ls-files -s '*.import'" {
		t.Errorf("%q %q %v", c.Keep, c.KeepKey, err)
	}
}
