package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testKey(t *testing.T, pkcs8 bool) (*rsa.PrivateKey, string) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, typ := x509.MarshalPKCS1PrivateKey(k), "RSA PRIVATE KEY"
	if pkcs8 {
		der, _ = x509.MarshalPKCS8PrivateKey(k)
		typ = "PRIVATE KEY"
	}
	p := filepath.Join(t.TempDir(), "k.pem")
	if err := os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return k, p
}

func TestAppJWT(t *testing.T) {
	for _, pkcs8 := range []bool{false, true} {
		k, p := testKey(t, pkcs8)
		key, err := readAppKey(p)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Unix(1000000, 0)
		jwt, err := appJWT(key, "42", now)
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.Split(jwt, ".")
		if len(parts) != 3 {
			t.Fatalf("jwt parts: %d", len(parts))
		}
		body, _ := base64.RawURLEncoding.DecodeString(parts[1])
		if string(body) != `{"iat":999940,"exp":1000540,"iss":"42"}` {
			t.Errorf("body %s", body)
		}
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if err := rsa.VerifyPKCS1v15(&k.PublicKey, crypto.SHA256, sum[:], sig); err != nil {
			t.Error(err)
		}
	}
}

func TestInstallationToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer J" {
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /repos/o/r/installation":
			json.NewEncoder(w).Encode(map[string]any{"id": 7})
		case "POST /app/installations/7/access_tokens":
			w.WriteHeader(201)
			json.NewEncoder(w).Encode(map[string]any{"token": "ghs_x"})
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	tok, err := installationToken(srv.Client(), srv.URL, "o/r", "J")
	if err != nil || tok != "ghs_x" {
		t.Fatalf("token %q err %v", tok, err)
	}
	if _, err := installationToken(srv.Client(), srv.URL, "o/missing", "J"); err == nil {
		t.Error("missing repo: no error")
	}
	if _, err := installationToken(srv.Client(), srv.URL, "o/r", "bad"); err == nil || strings.Contains(err.Error(), "bad") {
		t.Errorf("bad jwt: %v", err)
	}
}
