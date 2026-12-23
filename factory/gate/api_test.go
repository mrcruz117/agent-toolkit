package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPages(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Query().Get("page") == "" {
			w.Header().Set("Link", fmt.Sprintf(`<%s/x?page=2>; rel="next", <%s/x?page=2>; rel="last"`, srv.URL, srv.URL))
			json.NewEncoder(w).Encode([]int{1, 2})
			return
		}
		json.NewEncoder(w).Encode([]int{3})
	}))
	defer srv.Close()
	g := newGitHub(srv.URL, func() string { return "tok" })
	got, err := pages[int](g, "x")
	if err != nil || fmt.Sprint(got) != "[1 2 3]" {
		t.Fatalf("got %v err %v", got, err)
	}
}

func TestGitHubError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(422)
		w.Write([]byte(`{"message":"merge conflict between base and head"}`))
	}))
	defer srv.Close()
	err := newGitHub(srv.URL, func() string { return "" }).Do("PUT", "x", map[string]string{"a": "b"}, nil)
	he, ok := err.(*httpError)
	if !ok || he.Status != 422 || he.Body != `{"message":"merge conflict between base and head"}` {
		t.Fatalf("err %v", err)
	}
}

func TestLinearQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Query     string
			Variables map[string]any
		}
		json.NewDecoder(r.Body).Decode(&in)
		if r.Header.Get("Authorization") != "k" {
			w.WriteHeader(401)
			return
		}
		if in.Variables["id"] == "bad" {
			w.Write([]byte(`{"errors":[{"message":"not found"}]}`))
			return
		}
		w.Write([]byte(`{"data":{"issue":{"identifier":"TES-1"}}}`))
	}))
	defer srv.Close()
	l := newLinear(srv.URL, "k")
	var out struct{ Issue struct{ Identifier string } }
	if err := l.Query("q", map[string]any{"id": "TES-1"}, &out); err != nil || out.Issue.Identifier != "TES-1" {
		t.Fatalf("%v %+v", err, out)
	}
	if err := l.Query("q", map[string]any{"id": "bad"}, &out); err == nil || err.Error() != "linear: not found" {
		t.Errorf("err %v", err)
	}
}

func TestSendRetriesOnlyBeforeConnecting(t *testing.T) {
	defer func(d time.Duration) { resendPause = d }(resendPause)
	resendPause = 0
	for _, c := range []struct {
		name                   string
		badDials               int
		hangUp                 bool
		wantDials, wantReached int
		wantErr                bool
	}{
		{"blip", 2, false, 3, 1, false},
		{"down", 9, false, 3, 0, true},
		{"cut after sending", 0, true, 1, 1, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dials, reached, body := 0, 0, ""
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reached++
				b, _ := io.ReadAll(r.Body)
				body = string(b)
				if c.hangUp {
					panic(http.ErrAbortHandler)
				}
			}))
			g := newGitHub(srv.URL, func() string { return "" })
			g.hc.Transport = &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				dials++
				if dials <= c.badDials {
					return nil, errors.New("handshake timeout")
				}
				return (&net.Dialer{}).DialContext(ctx, network, addr)
			}}
			err := g.Do("POST", "x", map[string]string{"a": "b"}, nil)
			srv.Close()
			if (err != nil) != c.wantErr || dials != c.wantDials || reached != c.wantReached {
				t.Fatalf("err %v dials %d reached %d", err, dials, reached)
			}
			if reached > 0 && body != `{"a":"b"}` {
				t.Fatalf("body %q", body)
			}
		})
	}
}
