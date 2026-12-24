package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Name             string
	Dir              string
	Factory          string
	Repo             string
	Integration      string
	Default          string
	AppID            string
	AppSlug          string
	CodexEnv         string
	Codex            string
	Tracker          string
	LinearKey        string
	LinearTeam       string
	MaxRounds        int
	ReviewTimeout    time.Duration
	ReviewRetry      time.Duration
	ReviewsAtOnce    int
	StalePending     time.Duration
	ErrorRetry       time.Duration
	BuilderTimeout   time.Duration
	UpkeepReportWait time.Duration
	GeminiWatchEvery time.Duration
	GeminiLocal      bool
	GeminiLocalMax   int
	GeminiWatch      bool
	GeminiModel      string
	TmuxBin          string
	Check            string
	CatchUp          bool
	OneReview        bool
	Reviewer         string
	Backup           string
	Agy              string
}

func (c Config) Bot() string    { return c.AppSlug + "[bot]" }
func (c Config) testLine() bool { return c.ReviewsAtOnce > 1 && (c.CatchUp || c.OneReview) }
func (c Config) Owner() string  { o, _, _ := strings.Cut(c.Repo, "/"); return o }

func parseEnv(text string) map[string]string {
	env := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch {
		case len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && strings.IndexByte(v[1:], v[0]) >= 0:
			v = v[1 : 1+strings.IndexByte(v[1:], v[0])]
		default:
			if i := strings.IndexAny(v, " \t"); i >= 0 {
				v = v[:i]
			}
		}
		env[strings.TrimSpace(k)] = v
	}
	return env
}

func loadConfig(dir, factory, name string) (Config, error) {
	b, err := os.ReadFile(filepath.Join(dir, name+".env"))
	if err != nil {
		return Config{}, err
	}
	env := parseEnv(string(b))
	for _, k := range []string{"REPO", "INTEGRATION", "DEFAULT", "APP_ID", "CODEX_ENV", "APP_SLUG"} {
		if env[k] == "" {
			return Config{}, fmt.Errorf("%s: %s is not set", name, k)
		}
	}
	str := func(k, def string) string {
		if v := env[k]; v != "" {
			return v
		}
		return def
	}
	var bad []string
	num := func(k string, def int) int {
		v := env[k]
		if v == "" {
			return def
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			bad = append(bad, k)
			return def
		}
		return n
	}
	secs := func(k string, def int) time.Duration { return time.Duration(num(k, def)) * time.Second }
	c := Config{
		Name:             name,
		Dir:              dir,
		Factory:          factory,
		Repo:             env["REPO"],
		Integration:      env["INTEGRATION"],
		Default:          env["DEFAULT"],
		AppID:            env["APP_ID"],
		AppSlug:          env["APP_SLUG"],
		CodexEnv:         env["CODEX_ENV"],
		Codex:            str("CODEX", "codex"),
		Tracker:          str("TRACKER", "github"),
		LinearKey:        env["LINEAR_API_KEY"],
		LinearTeam:       env["LINEAR_TEAM"],
		MaxRounds:        num("MAX_ROUNDS", 3),
		ReviewTimeout:    secs("REVIEW_TIMEOUT", 1800),
		ReviewRetry:      secs("REVIEW_RETRY_TIMEOUT", 1800),
		ReviewsAtOnce:    max(1, num("REVIEWS_AT_ONCE", 1)),
		StalePending:     secs("STALE_PENDING", 3600),
		ErrorRetry:       secs("ERROR_RETRY", 600),
		BuilderTimeout:   secs("BUILDER_TIMEOUT", 3600),
		UpkeepReportWait: secs("UPKEEP_REPORT_WAIT", 14400),
		GeminiWatchEvery: secs("GEMINI_WATCH_EVERY", 600),
		GeminiLocal:      env["GEMINI_LOCAL"] == "1",
		GeminiLocalMax:   num("GEMINI_LOCAL_MAX", 2),
		GeminiWatch:      env["GEMINI_WATCH"] == "1",
		GeminiModel:      str("GEMINI_MODEL", "gemini-4-neon-high"),
		TmuxBin:          str("TMUX_BIN", "/opt/homebrew/bin/tmux"),
		Check:            env["CHECK"],
		Reviewer:         str("REVIEWER", "codex"),
		Backup:           env["BACKUP_REVIEWER"],
		Agy:              str("AGY", filepath.Join(os.Getenv("HOME"), ".local", "bin", "agy")),
		CatchUp:          env["CATCH_UP"] == "1" && env["CHECK"] != "",
	}
	if env["ONE_REVIEW"] == "1" {
		if c.Check == "" {
			return Config{}, fmt.Errorf("%s: ONE_REVIEW needs CHECK", name)
		}
		c.OneReview = true
	}
	if c.Reviewer != "codex" && c.Reviewer != "gemini" {
		return Config{}, fmt.Errorf("%s: unknown REVIEWER %s", name, c.Reviewer)
	}
	if c.Backup != "" && c.Backup != "gemini" {
		return Config{}, fmt.Errorf("%s: unknown BACKUP_REVIEWER %s", name, c.Backup)
	}
	if len(bad) > 0 {
		return Config{}, fmt.Errorf("%s: not a number: %s", name, strings.Join(bad, ", "))
	}
	switch c.Tracker {
	case "github":
	case "linear":
		if c.LinearKey == "" {
			return Config{}, fmt.Errorf("%s: LINEAR_API_KEY is not set", name)
		}
	default:
		return Config{}, fmt.Errorf("unknown tracker %s", c.Tracker)
	}
	return c, nil
}
