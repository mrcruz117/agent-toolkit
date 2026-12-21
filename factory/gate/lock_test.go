package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestLock(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "x.lock")
	var logs []string
	log := func(s string) { logs = append(logs, s) }
	now := time.Now()

	l, ok, _ := takeLock(dir, now, log)
	if !ok {
		t.Fatal("first take failed")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "pid")); string(b) != strconv.Itoa(os.Getpid())+"\n" {
		t.Errorf("pid file %q", b)
	}
	if _, ok, _ := takeLock(dir, now, log); ok {
		t.Error("took a held lock")
	}
	if _, ok, hung := takeLock(dir, now.Add(91*time.Minute), log); !ok || len(logs) != 1 || hung != strconv.Itoa(os.Getpid()) {
		t.Errorf("stale by age: ok=%v logs=%v hung=%q", ok, logs, hung)
	}
	os.WriteFile(filepath.Join(dir, "pid"), []byte("999999\n"), 0o644)
	if _, ok, hung := takeLock(dir, now, log); !ok || logs[1] != "stale lock removed (pid 999999)" || hung != "" {
		t.Errorf("dead pid: ok=%v logs=%v", ok, logs)
	}
	os.Remove(filepath.Join(dir, "pid"))
	if _, ok, _ := takeLock(dir, now, log); ok {
		t.Error("took a lock still being set up")
	}
	if _, ok, _ := takeLock(dir, now.Add(91*time.Minute), log); !ok || logs[2] != "stale lock removed (pid unknown)" {
		t.Errorf("no pid: ok=%v logs=%v", ok, logs)
	}
	l.release()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("lock not released")
	}
}

func TestLockReleaseKeepsOthers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "x.lock")
	l, ok, _ := takeLock(dir, time.Now(), func(string) {})
	if !ok {
		t.Fatal("take")
	}
	os.WriteFile(filepath.Join(dir, "pid"), []byte("424242\n"), 0o644)
	l.release()
	if _, err := os.Stat(filepath.Join(dir, "pid")); err != nil {
		t.Error("released another pass's lock")
	}
}
