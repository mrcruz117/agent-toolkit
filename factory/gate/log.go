package main

import (
	"fmt"
	"os"
	"time"
)

type logger struct {
	path string
	now  func() time.Time
}

func (l logger) line(text string) {
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", l.now().UTC().Format("2006-01-02T15:04:05Z"), text)
}
