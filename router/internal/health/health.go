// Package health actively probes every cell's ingress and tracks whether it
// can take traffic. Each cell exposes HEALTH_PATH through its own ingress
// controller (see k8s/cell-system), so a passing probe means the whole path
// router -> cell load balancer -> ingress -> pod works.
package health

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/example/cell-router/router/internal/registry"
)

// CellHealth is the externally visible health of one cell.
type CellHealth struct {
	Healthy     bool      `json:"healthy"`
	Checked     bool      `json:"checked"`
	ConsecFail  int       `json:"consecutive_failures"`
	ConsecOK    int       `json:"consecutive_successes"`
	LastError   string    `json:"last_error,omitempty"`
	LastChecked time.Time `json:"last_checked"`
	LatencyMS   int64     `json:"latency_ms"`
}

// Checker probes cells on an interval.
type Checker struct {
	client         *http.Client
	path           string
	interval       time.Duration
	unhealthyAfter int
	healthyAfter   int
	log            *slog.Logger

	mu    sync.RWMutex
	state map[string]*CellHealth // keyed by cell ID
}

// New builds a Checker.
func New(path string, interval, timeout time.Duration, unhealthyAfter, healthyAfter int, log *slog.Logger) *Checker {
	return &Checker{
		client: &http.Client{
			Timeout: timeout,
			// Never follow redirects: a redirect is not a healthy answer.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		path:           path,
		interval:       interval,
		unhealthyAfter: unhealthyAfter,
		healthyAfter:   healthyAfter,
		log:            log,
		state:          map[string]*CellHealth{},
	}
}

// Healthy reports whether a cell may receive traffic. A cell that has not been
// probed yet is treated as healthy so a freshly registered cell is not
// black-holed until the next tick (the router also probes it immediately).
func (c *Checker) Healthy(cellID string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	st, ok := c.state[cellID]
	if !ok {
		return true
	}
	return st.Healthy
}

// Status returns a copy of all cell health states.
func (c *Checker) Status() map[string]CellHealth {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[string]CellHealth, len(c.state))
	for id, st := range c.state {
		out[id] = *st
	}
	return out
}

// Run probes all cells every interval, and immediately whenever kick fires
// (the registry signals after each reload so new cells are probed at once).
func (c *Checker) Run(ctx context.Context, cells func() map[string]registry.Cell, kick <-chan struct{}) {
	t := time.NewTicker(c.interval)
	defer t.Stop()
	c.CheckAll(ctx, cells())
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-kick:
		}
		c.CheckAll(ctx, cells())
	}
}

// CheckAll probes the given cells concurrently and forgets removed cells.
func (c *Checker) CheckAll(ctx context.Context, cells map[string]registry.Cell) {
	var wg sync.WaitGroup
	for _, cell := range cells {
		wg.Add(1)
		go func(cell registry.Cell) {
			defer wg.Done()
			ok, latency, err := c.probe(ctx, cell.Endpoint)
			c.record(cell.ID, ok, latency, err)
		}(cell)
	}
	wg.Wait()

	c.mu.Lock()
	for id := range c.state {
		if _, ok := cells[id]; !ok {
			delete(c.state, id)
		}
	}
	c.mu.Unlock()
}

func (c *Checker) probe(ctx context.Context, endpoint string) (bool, time.Duration, error) {
	url := strings.TrimRight(endpoint, "/") + c.path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false, 0, err
	}
	req.Header.Set("User-Agent", "cell-router-healthcheck")
	start := time.Now()
	resp, err := c.client.Do(req)
	latency := time.Since(start)
	if err != nil {
		return false, latency, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return false, latency, &statusError{code: resp.StatusCode}
	}
	return true, latency, nil
}

func (c *Checker) record(cellID string, ok bool, latency time.Duration, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	st, exists := c.state[cellID]
	if !exists {
		// First result decides immediately; thresholds apply to transitions.
		st = &CellHealth{Healthy: ok}
		c.state[cellID] = st
	}
	prev := st.Healthy
	st.Checked = true
	st.LastChecked = time.Now()
	st.LatencyMS = latency.Milliseconds()
	if ok {
		st.ConsecOK++
		st.ConsecFail = 0
		st.LastError = ""
		if st.ConsecOK >= c.healthyAfter {
			st.Healthy = true
		}
	} else {
		st.ConsecFail++
		st.ConsecOK = 0
		st.LastError = err.Error()
		if st.ConsecFail >= c.unhealthyAfter {
			st.Healthy = false
		}
	}
	if exists && prev != st.Healthy {
		if st.Healthy {
			c.log.Info("cell is healthy", "cell", cellID)
		} else {
			c.log.Warn("cell is unhealthy", "cell", cellID, "err", st.LastError)
		}
	} else if !exists && !st.Healthy {
		c.log.Warn("cell is unhealthy", "cell", cellID, "err", st.LastError)
	}
}

type statusError struct{ code int }

func (e *statusError) Error() string { return "unexpected status " + http.StatusText(e.code) }
