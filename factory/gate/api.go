package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"regexp"
	"strings"
	"time"
)

type httpError struct {
	Status int
	Body   string
}

func (e *httpError) Error() string {
	var m struct {
		Message string
		Errors  []struct{ Message string }
	}
	if json.Unmarshal([]byte(e.Body), &m) == nil {
		if m.Message == "" && len(m.Errors) > 0 {
			m.Message = m.Errors[0].Message
		}
		if m.Message != "" {
			return fmt.Sprintf("gh: %s (HTTP %d)", m.Message, e.Status)
		}
	}
	return fmt.Sprintf("gh: %s (HTTP %d)", e.Body, e.Status)
}

var resendPause = 2 * time.Second

func send(hc *http.Client, method, url string, header map[string]string, in, out any) (http.Header, error) {
	for try := 1; ; try++ {
		connected := false
		h, err := sendOnce(hc, method, url, header, in, out, &connected)
		if err == nil || connected || try == 3 {
			return h, err
		}
		time.Sleep(resendPause)
	}
}

func sendOnce(hc *http.Client, method, url string, header map[string]string, in, out any, connected *bool) (http.Header, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		return nil, err
	}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { *connected = true },
	}))
	for k, v := range header {
		req.Header.Set(k, v)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, &httpError{resp.StatusCode, string(bytes.TrimSpace(b))}
	}
	if out == nil {
		return resp.Header, nil
	}
	if s, ok := out.(*string); ok {
		*s = string(b)
		return resp.Header, nil
	}
	return resp.Header, json.Unmarshal(b, out)
}

type GitHub struct {
	hc    *http.Client
	api   string
	token func() string
	onErr func(what string, err error)
}

func (g *GitHub) report(method, path string, err error) error {
	if err != nil && g.onErr != nil {
		g.onErr(method+" "+path, err)
	}
	return err
}

func newGitHub(api string, token func() string) *GitHub {
	return &GitHub{hc: &http.Client{Timeout: 60 * time.Second}, api: api, token: token}
}

func (g *GitHub) headers(accept string) map[string]string {
	if accept == "" {
		accept = "application/vnd.github+json"
	}
	return map[string]string{"Authorization": "Bearer " + g.token(), "Accept": accept, "X-GitHub-Api-Version": "2022-11-28"}
}

func (g *GitHub) Do(method, path string, in, out any) error {
	_, err := send(g.hc, method, g.api+"/"+path, g.headers(""), in, out)
	return g.report(method, path, err)
}

func (g *GitHub) Raw(path string) (string, error) {
	var s string
	_, err := send(g.hc, "GET", g.api+"/"+path, g.headers("application/vnd.github.raw"), nil, &s)
	var he *httpError
	if errors.As(err, &he) && he.Status == 404 {
		return s, err
	}
	return s, g.report("GET", path, err)
}

var nextLink = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

func pages[T any](g *GitHub, path string) ([]T, error) {
	var all []T
	url := g.api + "/" + path
	for url != "" {
		var page []T
		h, err := send(g.hc, "GET", url, g.headers(""), nil, &page)
		if err != nil {
			return nil, g.report("GET", path, err)
		}
		all = append(all, page...)
		url = ""
		if m := nextLink.FindStringSubmatch(h.Get("Link")); m != nil {
			url = m[1]
		}
	}
	return all, nil
}

type Linear struct {
	hc    *http.Client
	url   string
	key   string
	onErr func(what string, err error)
}

func newLinear(url, key string) *Linear {
	return &Linear{hc: &http.Client{Timeout: 60 * time.Second}, url: url, key: key}
}

func (l *Linear) Query(q string, vars map[string]any, out any) error {
	err := l.query(q, vars, out)
	if err != nil && l.onErr != nil {
		op, _, _ := strings.Cut(strings.TrimSpace(q), "{")
		l.onErr(strings.TrimSpace(op), err)
	}
	return err
}

func (l *Linear) query(q string, vars map[string]any, out any) error {
	if vars == nil {
		vars = map[string]any{}
	}
	var resp struct {
		Data   json.RawMessage
		Errors []struct{ Message string }
	}
	if _, err := send(l.hc, "POST", l.url, map[string]string{"Authorization": l.key}, map[string]any{"query": q, "variables": vars}, &resp); err != nil {
		return err
	}
	if len(resp.Errors) > 0 {
		return errors.New("linear: " + resp.Errors[0].Message)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(resp.Data, out)
}
