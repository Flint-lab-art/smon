package notifier

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"smon/internal/config"
)

func TestSendBuildsBarkRequestAndDeduplicates(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/key/title" || r.URL.Query().Get("subtitle") != "sub" || r.URL.Query().Get("body") != "body" || r.URL.Query().Get("group") != "ops" {
			t.Errorf("unexpected request: %s", r.URL.String())
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	n := New(config.BarkConfig{BaseURL: server.URL, DeviceKey: "key", Group: "ops"})
	for i := 0; i < 2; i++ {
		if err := n.Send(context.Background(), LevelCritical, "title", "sub", "body"); err != nil {
			t.Fatal(err)
		}
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}
}

func TestQuietHoursSkipsOnlyActiveAndPassive(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer server.Close()
	n := New(config.BarkConfig{BaseURL: server.URL, DeviceKey: "key", QuietHours: "00:00-23:59"})
	if err := n.Send(context.Background(), LevelActive, "a", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := n.Send(context.Background(), LevelPassive, "p", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := n.Send(context.Background(), LevelCritical, "c", "", ""); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1", requests.Load())
	}
}

func TestSendDedupUsesCallerKey(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer server.Close()
	n := New(config.BarkConfig{BaseURL: server.URL, DeviceKey: "key"})
	n.dedupTTL = time.Hour
	for i := 0; i < 2; i++ {
		if err := n.SendDedup(context.Background(), "same", LevelCritical, "title", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1", requests.Load())
	}
}
