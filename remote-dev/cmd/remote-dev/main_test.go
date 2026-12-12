package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProbeHTTP(t *testing.T) {
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer healthy.Close()
	if err := probeHTTP(context.Background(), healthy.URL); err != nil {
		t.Fatalf("probeHTTP healthy: %v", err)
	}

	unhealthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer unhealthy.Close()
	if err := probeHTTP(context.Background(), unhealthy.URL); err == nil {
		t.Fatal("probeHTTP accepted a 503")
	}

	if err := probeHTTP(context.Background(), "http://127.0.0.1:1/healthz"); err == nil {
		t.Fatal("probeHTTP accepted a refused connection")
	}
}
