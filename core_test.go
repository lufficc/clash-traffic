package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestConnectToAndConsumePrefer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "v1.19.5", "meta": true})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	c := &Core{
		file:      settingsFile{Settings: defaultSettings()},
		reconnect: make(chan struct{}, 1),
	}

	// Unreachable endpoint fails without queueing a reconnect.
	if err := c.ConnectTo(context.Background(), "http://127.0.0.1:1"); err == nil {
		t.Fatal("expected error for unreachable endpoint")
	}
	select {
	case <-c.reconnect:
		t.Fatal("should not trigger reconnect on failed ConnectTo")
	default:
	}

	// Reachable endpoint sets prefer and triggers reconnect.
	if err := c.ConnectTo(context.Background(), srv.URL); err != nil {
		t.Fatalf("ConnectTo: %v", err)
	}
	select {
	case <-c.reconnect:
	default:
		t.Fatal("expected reconnect signal")
	}

	// connect consumes prefer once and connects to the chosen core.
	ep, ver, err := c.connect(context.Background())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if ep.String() != srv.URL || ver != "v1.19.5" {
		t.Fatalf("got %s (%s), want %s (v1.19.5)", ep, ver, srv.URL)
	}
	if c.prefer != nil {
		t.Fatal("prefer should be cleared once consumed")
	}

	// Reconnect clears any pending prefer.
	if err := c.ConnectTo(context.Background(), srv.URL); err != nil {
		t.Fatalf("ConnectTo 2: %v", err)
	}
	c.Reconnect()
	if c.prefer != nil {
		t.Fatal("Reconnect should clear prefer")
	}
}
