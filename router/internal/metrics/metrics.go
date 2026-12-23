// Package metrics exposes a few Prometheus-format counters without pulling in
// the full client library.
package metrics

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"sync"
	"time"
)

type reqKey struct {
	cell   string
	code   int
	reason string
}

type reqVal struct {
	count  uint64
	secSum float64
}

// Metrics is safe for concurrent use.
type Metrics struct {
	mu       sync.Mutex
	requests map[reqKey]*reqVal
}

// New creates an empty metrics registry.
func New() *Metrics { return &Metrics{requests: map[reqKey]*reqVal{}} }

// ObserveRequest records one proxied or rejected request.
// cell is "" for requests rejected before a cell was chosen.
// reason is a short machine label: "proxied", "unknown_tenant", "cell_unhealthy", ...
func (m *Metrics) ObserveRequest(cell string, code int, reason string, d time.Duration) {
	k := reqKey{cell: cell, code: code, reason: reason}
	m.mu.Lock()
	v, ok := m.requests[k]
	if !ok {
		v = &reqVal{}
		m.requests[k] = v
	}
	v.count++
	v.secSum += d.Seconds()
	m.mu.Unlock()
}

// Gauge is a labelled gauge value supplied at scrape time.
type Gauge struct {
	Name   string
	Help   string
	Labels map[string]string
	Value  float64
}

// Write renders all metrics plus the supplied gauges in Prometheus text format.
func (m *Metrics) Write(w io.Writer, gauges []Gauge) {
	m.mu.Lock()
	keys := make([]reqKey, 0, len(m.requests))
	for k := range m.requests {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].cell != keys[j].cell {
			return keys[i].cell < keys[j].cell
		}
		if keys[i].code != keys[j].code {
			return keys[i].code < keys[j].code
		}
		return keys[i].reason < keys[j].reason
	})
	fmt.Fprintln(w, "# HELP router_requests_total Requests handled by the router.")
	fmt.Fprintln(w, "# TYPE router_requests_total counter")
	for _, k := range keys {
		fmt.Fprintf(w, "router_requests_total{cell=%q,code=\"%d\",reason=%q} %d\n", k.cell, k.code, k.reason, m.requests[k].count)
	}
	fmt.Fprintln(w, "# HELP router_request_duration_seconds_sum Total time spent handling requests.")
	fmt.Fprintln(w, "# TYPE router_request_duration_seconds_sum counter")
	for _, k := range keys {
		fmt.Fprintf(w, "router_request_duration_seconds_sum{cell=%q,code=\"%d\",reason=%q} %s\n", k.cell, k.code, k.reason,
			strconv.FormatFloat(m.requests[k].secSum, 'f', 6, 64))
	}
	m.mu.Unlock()

	seen := map[string]bool{}
	for _, g := range gauges {
		if !seen[g.Name] {
			fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s gauge\n", g.Name, g.Help, g.Name)
			seen[g.Name] = true
		}
		fmt.Fprintf(w, "%s%s %s\n", g.Name, labels(g.Labels), strconv.FormatFloat(g.Value, 'f', -1, 64))
	}
}

func labels(l map[string]string) string {
	if len(l) == 0 {
		return ""
	}
	ks := make([]string, 0, len(l))
	for k := range l {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	s := "{"
	for i, k := range ks {
		if i > 0 {
			s += ","
		}
		s += fmt.Sprintf("%s=%q", k, l[k])
	}
	return s + "}"
}
