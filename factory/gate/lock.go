package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const lockStale = 90 * time.Minute

type lock struct{ dir string }

func alive(pid int) bool { return pid > 0 && syscall.Kill(pid, 0) == nil }

func takeLock(dir string, now time.Time, log func(string)) (*lock, bool, string) {
	if err := os.Mkdir(dir, 0o755); err != nil {
		b, _ := os.ReadFile(filepath.Join(dir, "pid"))
		raw := strings.TrimSpace(string(b))
		pid, _ := strconv.Atoi(raw)
		st, err := os.Stat(dir)
		old := err == nil && now.Sub(st.ModTime()) > lockStale
		hung := ""
		if raw == "" && !old {
			return nil, false, ""
		}
		if raw != "" && alive(pid) {
			if !old {
				return nil, false, ""
			}
			hung = raw
		}
		if raw == "" {
			raw = "unknown"
		}
		log(fmt.Sprintf("stale lock removed (pid %s)", raw))
		os.Remove(filepath.Join(dir, "pid"))
		os.Remove(dir)
		if os.Mkdir(dir, 0o755) != nil {
			return nil, false, ""
		}
		os.WriteFile(filepath.Join(dir, "pid"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644)
		return &lock{dir}, true, hung
	}
	os.WriteFile(filepath.Join(dir, "pid"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644)
	return &lock{dir}, true, ""
}

func (l *lock) renew(now time.Time) { os.Chtimes(l.dir, now, now) }

func (l *lock) release() {
	b, _ := os.ReadFile(filepath.Join(l.dir, "pid"))
	if strings.TrimSpace(string(b)) != strconv.Itoa(os.Getpid()) {
		return
	}
	os.Remove(filepath.Join(l.dir, "pid"))
	os.Remove(l.dir)
}
