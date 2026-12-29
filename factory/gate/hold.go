package main

import (
	"fmt"
	"time"
)

const holdLabel = "hold-tests"

var holdLimit = time.Hour

type Hold struct {
	N     int
	Until time.Time
	Over  bool
}

func (w *World) holds() []Hold {
	labelled, err := pages[struct {
		Number      int
		PullRequest any `json:"pull_request"`
	}](w.gh, fmt.Sprintf("repos/%s/issues?state=open&per_page=100&labels=%s", w.c.Repo, holdLabel))
	if err != nil {
		return nil
	}
	var out []Hold
	for _, p := range labelled {
		if p.PullRequest == nil {
			continue
		}
		events, err := pages[struct {
			Event     string
			CreatedAt time.Time `json:"created_at"`
			Label     struct{ Name string }
		}](w.gh, fmt.Sprintf("repos/%s/issues/%d/events?per_page=100", w.c.Repo, p.Number))
		if err != nil {
			continue
		}
		var added time.Time
		for _, e := range events {
			if e.Event == "labeled" && e.Label.Name == holdLabel && e.CreatedAt.After(added) {
				added = e.CreatedAt
			}
		}
		if !added.IsZero() {
			until := added.Add(holdLimit)
			out = append(out, Hold{p.Number, until, !w.now().Before(until)})
		}
	}
	return out
}

func lastHold(holds []Hold) (last Hold, on bool) {
	for _, h := range holds {
		if !h.Over && h.Until.After(last.Until) {
			last, on = h, true
		}
	}
	return last, on
}

func (w *World) testsHeld(log func(string)) bool {
	holds := w.holds()
	for _, h := range holds {
		if h.Over && w.gh.Do("DELETE", fmt.Sprintf("repos/%s/issues/%d/labels/%s", w.c.Repo, h.N, holdLabel), nil, nil) == nil {
			log(fmt.Sprintf("#%d label %s removed: it was on for %d minutes", h.N, holdLabel, int(holdLimit/time.Minute)))
		}
	}
	h, on := lastHold(holds)
	if on && !w.holding {
		log(fmt.Sprintf("merge tests held by #%d until %s", h.N, h.Until.UTC().Format("15:04 MST")))
	}
	if !on && w.holding {
		log("merge tests are no longer held")
	}
	w.holding, w.holdRead = on, time.Now()
	return on
}
