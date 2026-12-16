package client

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func init() { RetryBaseDelay = time.Millisecond }

func TestSafeGetStatusErrors(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if ua := r.UserAgent(); strings.Contains(ua, "example.com") || !strings.Contains(ua, "+https://github.com/hossam1522/VerifiSci") {
			t.Errorf("bad UA %q", ua)
		}
		switch r.URL.Path {
		case "/404":
			w.WriteHeader(404)
		case "/500":
			w.WriteHeader(500)
		case "/429long":
			w.Header().Set("Retry-After", "3600")
			w.WriteHeader(429)
		case "/429once":
			if calls.Load() == 1 {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(429)
				return
			}
			w.Write([]byte("ok"))
		case "/big":
			w.Write([]byte(strings.Repeat("x", 100)))
		}
	}))
	defer srv.Close()

	_, err := SafeGet(srv.URL+"/404", nil, 3)
	if !IsNotFound(err) {
		t.Fatalf("404: want not found, got %v", err)
	}

	calls.Store(0)
	_, err = SafeGet(srv.URL+"/500", nil, 3)
	var he *HTTPError
	if !errors.As(err, &he) || he.StatusCode != 500 || IsNotFound(err) || calls.Load() != 3 {
		t.Fatalf("500: got %v after %d calls", err, calls.Load())
	}

	calls.Store(0)
	start := time.Now()
	_, err = SafeGet(srv.URL+"/429long", nil, 3)
	if !errors.As(err, &he) || he.StatusCode != 429 || calls.Load() != 1 || time.Since(start) > 2*time.Second {
		t.Fatalf("429 long: got %v after %d calls", err, calls.Load())
	}

	calls.Store(0)
	body, err := SafeGet(srv.URL+"/429once", nil, 3)
	if err != nil || string(body) != "ok" {
		t.Fatalf("429 then ok: %q %v", body, err)
	}

	old := MaxBodyBytes
	MaxBodyBytes = 10
	defer func() { MaxBodyBytes = old }()
	if _, err := SafeGet(srv.URL+"/big", nil, 1); err == nil {
		t.Fatal("oversized body accepted")
	}
}
