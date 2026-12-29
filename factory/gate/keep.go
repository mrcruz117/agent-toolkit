package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const keepFor = 7 * 24 * time.Hour

type Keep struct {
	dir   string
	repo  string
	paths []string
	key   string
	since time.Time
}

func (c Config) keepDir() string { return filepath.Join(c.Dir, "catchup", c.Name+"-kept") }

func startKeep(c Config, repo string, env []string, now time.Time) (k Keep, notes []string) {
	k = Keep{dir: c.keepDir(), repo: repo, since: now}
	for _, p := range c.Keep {
		if err := keepable(repo, p, env); err != nil {
			notes = append(notes, fmt.Sprintf("KEEP refused %s: %v", p, err))
			continue
		}
		k.paths = append(k.paths, filepath.Clean(p))
	}
	if len(k.paths) == 0 {
		return k, notes
	}
	cmd := exec.Command("bash", "-c", "set -eo pipefail; "+c.KeepKey)
	cmd.Dir, cmd.Env = repo, env
	out, err := cmd.Output()
	if k.key = strings.TrimSpace(string(out)); err != nil || k.key == "" {
		k.paths = nil
		return k, append(notes, fmt.Sprintf("nothing kept: KEEP_KEY gave no answer (%v)", err))
	}
	since, err := k.take(now)
	if err != nil {
		for _, p := range k.paths {
			os.RemoveAll(filepath.Join(repo, p))
		}
		return k, append(notes, "tests start from empty: "+err.Error())
	}
	k.since = since
	return k, notes
}

func keepable(repo, p string, env []string) error {
	if !filepath.IsLocal(p) || filepath.Clean(p) == "." {
		return errors.New("it is not a folder inside the repository")
	}
	git := func(args ...string) ([]byte, error) {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = env
		return cmd.Output()
	}
	if _, err := git("check-ignore", "-q", "--", filepath.Clean(p)+"/"); err != nil {
		return errors.New("git does not ignore it")
	}
	if tracked, err := git("ls-files", "--", filepath.Clean(p)); err != nil || len(tracked) > 0 {
		return errors.New("git tracks files in it")
	}
	return nil
}

func (k Keep) take(now time.Time) (time.Time, error) {
	since, err := strconv.ParseInt(readTrim(filepath.Join(k.dir, "since")), 10, 64)
	if err != nil {
		return now, errors.New("nothing is kept yet")
	}
	began := time.Unix(since, 0)
	if age := now.Sub(began); age < 0 || age >= keepFor {
		return now, errors.New("the kept files are 7 days old")
	}
	same := strings.Split(k.key, "\n")
	for _, line := range strings.Split(readTrim(filepath.Join(k.dir, "key")), "\n") {
		if !slices.Contains(same, line) {
			return now, fmt.Errorf("changed since the kept files were made: %q", line)
		}
	}
	for _, p := range k.paths {
		from, to := filepath.Join(k.dir, "files", p), filepath.Join(k.repo, p)
		if st, err := os.Lstat(from); err != nil || !st.IsDir() {
			return now, fmt.Errorf("%s is not among the kept files", p)
		}
		if err := copyDir(from, to); err != nil {
			return now, fmt.Errorf("copying %s: %v", p, err)
		}
	}
	return began, nil
}

func copyDir(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	if exec.Command("cp", "-c", "-R", from, to).Run() == nil {
		return nil
	}
	if err := os.RemoveAll(to); err != nil {
		return err
	}
	return exec.Command("cp", "-R", from, to).Run()
}

func (k Keep) save() error {
	if len(k.paths) == 0 {
		return nil
	}
	fresh, old := k.dir+".new", k.dir+".old"
	os.RemoveAll(fresh)
	os.RemoveAll(old)
	defer os.RemoveAll(fresh)
	defer os.RemoveAll(old)
	for _, p := range k.paths {
		from, to := filepath.Join(k.repo, p), filepath.Join(fresh, "files", p)
		if st, err := os.Lstat(from); err != nil || !st.IsDir() {
			return fmt.Errorf("the tests left no folder %s", p)
		}
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err := os.Rename(from, to); err != nil {
			return err
		}
	}
	if err := errors.Join(writeFile(filepath.Join(fresh, "key"), k.key), writeFile(filepath.Join(fresh, "since"), fmt.Sprint(k.since.Unix()))); err != nil {
		return err
	}
	if err := os.Rename(k.dir, old); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(fresh, k.dir)
}
