package health

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/example/cell-router/router/internal/registry"
)

func TestThresholds(t *testing.T) {
	var up atomic.Bool
	up.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/__cell/healthz" {
			w.WriteHeader(404)
			return
		}
		if !up.Load() {
			w.WriteHeader(503)
		}
	}))
	defer srv.Close()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	c := New("/__cell/healthz", time.Second, time.Second, 2, 2, log)
	cells := map[string]registry.Cell{"c1": {ID: "c1", Endpoint: srv.URL}}
	ctx := context.Background()

	if !c.Healthy("c1") {
		t.Fatal("unprobed cell should be optimistic")
	}
	c.CheckAll(ctx, cells)
	if !c.Healthy("c1") {
		t.Fatal("should be healthy after passing probe")
	}

	up.Store(false)
	c.CheckAll(ctx, cells)
	if !c.Healthy("c1") {
		t.Fatal("one failure must not flip the cell (threshold 2)")
	}
	c.CheckAll(ctx, cells)
	if c.Healthy("c1") {
		t.Fatal("two failures should mark the cell unhealthy")
	}

	up.Store(true)
	c.CheckAll(ctx, cells)
	if c.Healthy("c1") {
		t.Fatal("one success must not recover the cell (threshold 2)")
	}
	c.CheckAll(ctx, cells)
	if !c.Healthy("c1") {
		t.Fatal("two successes should recover the cell")
	}

	c.CheckAll(ctx, map[string]registry.Cell{})
	if _, ok := c.Status()["c1"]; ok {
		t.Fatal("removed cells should be forgotten")
	}
}
