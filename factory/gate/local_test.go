package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalBuild(t *testing.T) {
	const clone = "for a; do case $a in --reference-if-able) ref=1 ;; *) [ \"$ref\" = 1 ] && echo \"$a\" > \"$HOME/ref\"; ref= ;; esac; done\nmkdir repo && cd repo && git init -q && git -c user.name=t -c user.email=t@t commit -q --allow-empty -m start && git update-ref refs/remotes/origin/dev HEAD\n"
	const hangs = "trap '' TERM\nsleep 61.5 & echo $! > \"$HOME/pid\"\nwait; sleep 61.5\n"
	for _, tc := range []struct{ name, gh, agy, want, not string }{
		{"works", clone, "echo built", "built\nexit 0", "limit"},
		{"slow download", "sleep 2\n" + clone, "sleep 1; echo built", "built\nexit 0", "limit"},
		{"download fails", "echo reset; exit 7", "echo built", "reset\nexit 7", "built"},
		{"download hangs", hangs, "echo built", "the download did not finish in time", "built"},
		{"run hangs", clone, hangs, "stopped at the time limit", "exit 0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			bin := filepath.Join(home, ".local", "bin")
			os.MkdirAll(bin, 0o755)
			stub := func(name, body string) string {
				path := filepath.Join(bin, name)
				os.WriteFile(path, []byte("#!/bin/bash\n"+body+"\n"), 0o755)
				return path
			}
			stub("gh", tc.gh)
			prompt, log := filepath.Join(home, "prompt"), filepath.Join(home, "run.log")
			writeFile(prompt, "do it")
			downloads := "4"
			if tc.name == "slow download" {
				downloads = "20"
			}
			cmd := exec.Command("bash", "agy-local.sh", "own/lab", prompt, log)
			cmd.Env = append(cleanEnv(), "HOME="+home, "AGY="+stub("agy", tc.agy), "GEMINI_DOWNLOAD_LIMIT="+downloads, "GEMINI_LOCAL_LIMIT=2",
				"TMUX_BIN="+stub("tmux", `eval "${@: -1}"`))
			start := time.Now()
			if out, err := cmd.CombinedOutput(); err != nil && !strings.HasPrefix(tc.name, "download") {
				t.Fatalf("%v: %s", err, out)
			}
			got := readTrim(log)
			if !strings.Contains(got, tc.want) || strings.Contains(got, tc.not) || time.Since(start) > 40*time.Second {
				t.Errorf("after %v: %s", time.Since(start), got)
			}
			if pid := readTrim(filepath.Join(home, "pid")); pid != "" && exec.Command("kill", "-0", pid).Run() == nil {
				t.Error("something it started is still running")
			}
			if strings.HasSuffix(tc.gh, clone) && readTrim(filepath.Join(home, "ref")) != filepath.Join(home, ".factory", "catchup", "lab.git") {
				t.Errorf("reused %q", readTrim(filepath.Join(home, "ref")))
			}
			if left, _ := filepath.Glob(filepath.Join(home, ".factory", "local", "*", "repo")); len(left) > 0 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}
