package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseEnv(t *testing.T) {
	got := parseEnv(`REPO=a/b
# comment
CODEX="/Applications/My App/codex"
PROJECT_NAME=            # name on the card
SINGLE='x y'
export TRACKER=linear
KEY=v=w
`)
	want := map[string]string{
		"REPO": "a/b", "CODEX": "/Applications/My App/codex", "PROJECT_NAME": "",
		"SINGLE": "x y", "TRACKER": "linear", "KEY": "v=w",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func writeEnv(t *testing.T, body string) string {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "p.env"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

const minimalEnv = "REPO=o/r\nINTEGRATION=dev\nDEFAULT=main\nAPP_ID=1\nCODEX_ENV=e\nAPP_SLUG=gate\n"

func TestLoadConfigDefaults(t *testing.T) {
	c, err := loadConfig(writeEnv(t, minimalEnv), "/f", "p")
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxRounds != 3 || c.Codex != "codex" || c.Tracker != "github" || c.ReviewTimeout != 1800*time.Second ||
		c.StalePending != time.Hour || c.ErrorRetry != 10*time.Minute || c.BuilderTimeout != time.Hour ||
		c.UpkeepReportWait != 4*time.Hour || c.GeminiLocalMax != 2 || c.Bot() != "gate[bot]" || c.Owner() != "o" {
		t.Errorf("defaults: %+v", c)
	}
}

func TestLoadConfigErrors(t *testing.T) {
	for name, body := range map[string]string{
		"missing repo":       "INTEGRATION=dev\nDEFAULT=main\nAPP_ID=1\nCODEX_ENV=e\nAPP_SLUG=gate\n",
		"linear without key": minimalEnv + "TRACKER=linear\n",
		"unknown tracker":    minimalEnv + "TRACKER=jira\n",
		"unknown reviewer":   minimalEnv + "REVIEWER=llama\n",
		"unknown backup":     minimalEnv + "BACKUP_REVIEWER=claude\n",
		"bad number":         minimalEnv + "MAX_ROUNDS=three\n",
	} {
		if _, err := loadConfig(writeEnv(t, body), "/f", "p"); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
