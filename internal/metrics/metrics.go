// Package metrics implements a minimal Prometheus text-format exporter
// for the agent's hot counters. Lives in-process; no third-party deps.
package metrics

import (
	"fmt"
	"io"
	"sort"
	"sync"
	"sync/atomic"
)

// Registry is the agent's metric store. All counters and histograms are
// goroutine-safe and emit zero allocations on the hot path.
type Registry struct {
	decisions       sync.Map // map[string]*int64  keyed by flagKey|source
	datafilePolls   sync.Map // map[string]*int64  keyed by status
	decideHistogram histogram
}

// New creates an empty Registry with a histogram pre-sized for
// micro-second-scale decision latencies.
func New() *Registry {
	return &Registry{
		decideHistogram: histogram{
			// Buckets in microseconds — covers µs to seconds.
			buckets: []float64{10, 50, 100, 500, 1000, 5000, 10000, 50000, 100000},
		},
	}
}

// IncDecision bumps avsb_decisions_total{flagKey, source}.
func (r *Registry) IncDecision(flagKey, source string) {
	key := flagKey + "|" + source
	v, _ := r.decisions.LoadOrStore(key, new(int64))
	atomic.AddInt64(v.(*int64), 1)
}

// ObserveDecide records one decide duration in microseconds.
func (r *Registry) ObserveDecide(micros int64) {
	r.decideHistogram.Observe(float64(micros))
}

// IncDatafilePoll bumps avsb_datafile_polls_total{status}. Status is
// "success" or "failure".
func (r *Registry) IncDatafilePoll(status string) {
	v, _ := r.datafilePolls.LoadOrStore(status, new(int64))
	atomic.AddInt64(v.(*int64), 1)
}

// WriteText emits the current registry state in Prometheus text format.
func (r *Registry) WriteText(w io.Writer) {
	fmt.Fprintln(w, "# HELP avsb_decisions_total Decisions made by the agent")
	fmt.Fprintln(w, "# TYPE avsb_decisions_total counter")
	type kv struct {
		k string
		v int64
	}
	rows := []kv{}
	r.decisions.Range(func(k, v interface{}) bool {
		rows = append(rows, kv{k.(string), atomic.LoadInt64(v.(*int64))})
		return true
	})
	sort.Slice(rows, func(i, j int) bool { return rows[i].k < rows[j].k })
	for _, row := range rows {
		flagKey, source := splitKey(row.k)
		fmt.Fprintf(w, "avsb_decisions_total{flagKey=%q,source=%q} %d\n", flagKey, source, row.v)
	}

	fmt.Fprintln(w, "# HELP avsb_datafile_polls_total Datafile fetch attempts")
	fmt.Fprintln(w, "# TYPE avsb_datafile_polls_total counter")
	polls := []kv{}
	r.datafilePolls.Range(func(k, v interface{}) bool {
		polls = append(polls, kv{k.(string), atomic.LoadInt64(v.(*int64))})
		return true
	})
	sort.Slice(polls, func(i, j int) bool { return polls[i].k < polls[j].k })
	for _, row := range polls {
		fmt.Fprintf(w, "avsb_datafile_polls_total{status=%q} %d\n", row.k, row.v)
	}

	fmt.Fprintln(w, "# HELP avsb_decide_duration_micros_histogram Decide latency in microseconds")
	fmt.Fprintln(w, "# TYPE avsb_decide_duration_micros_histogram histogram")
	r.decideHistogram.WriteText(w, "avsb_decide_duration_micros_histogram")
}

func splitKey(k string) (string, string) {
	for i := 0; i < len(k); i++ {
		if k[i] == '|' {
			return k[:i], k[i+1:]
		}
	}
	return k, ""
}

// histogram is a simple cumulative-bucket histogram. Thread-safe via a
// mutex; expected QPS is small and the lock is only held during Observe.
type histogram struct {
	mu      sync.Mutex
	buckets []float64
	counts  []int64
	sum     float64
	count   int64
}

// Observe records one sample.
func (h *histogram) Observe(v float64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.counts) == 0 {
		h.counts = make([]int64, len(h.buckets))
	}
	h.sum += v
	h.count++
	for i, b := range h.buckets {
		if v <= b {
			h.counts[i]++
		}
	}
}

// WriteText emits the histogram in Prometheus text format.
func (h *histogram) WriteText(w io.Writer, name string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.counts) == 0 {
		h.counts = make([]int64, len(h.buckets))
	}
	for i, b := range h.buckets {
		fmt.Fprintf(w, "%s_bucket{le=\"%g\"} %d\n", name, b, h.counts[i])
	}
	fmt.Fprintf(w, "%s_bucket{le=\"+Inf\"} %d\n", name, h.count)
	fmt.Fprintf(w, "%s_sum %g\n", name, h.sum)
	fmt.Fprintf(w, "%s_count %d\n", name, h.count)
}
