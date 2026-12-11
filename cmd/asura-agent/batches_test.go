package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// deliver runs finished checks through the agent's batching and reports which
// of them the server acknowledged.
func deliver(t *testing.T, srv *httptest.Server, results []result) map[int64]bool {
	t.Helper()
	a := newAgent(srv.Client(), srv.URL, "fixture", nil, testLogger)
	var work sync.WaitGroup
	for _, r := range results {
		a.running++
		a.runs[r.MonitorID] = checkRun{pending: true}
		a.collect(r)
		a.startPost(context.Background(), &work)
		if a.posting {
			a.settle(<-a.posted)
		}
	}
	for !a.batch.empty() {
		a.startPost(context.Background(), &work)
		a.settle(<-a.posted)
	}
	acknowledged := make(map[int64]bool)
	for id, run := range a.runs {
		if run.pending {
			t.Errorf("monitor %d never settled", id)
		}
		acknowledged[id] = run.acknowledged
	}
	return acknowledged
}

func TestAgentBatchAcknowledgementsAndOversizedIsolation(t *testing.T) {
	for _, scenario := range []string{"complete", "http failure", "partial acceptance", "server error", "oversized"} {
		t.Run(scenario, func(t *testing.T) {
			var mu sync.Mutex
			var received []int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var batch []result
				if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				mu.Lock()
				defer mu.Unlock()
				for _, r := range batch {
					received = append(received, r.MonitorID)
				}
				if len(received) == 2 {
					switch scenario {
					case "http failure":
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					case "partial acceptance":
						json.NewEncoder(w).Encode(map[string]int{"accepted": 0})
						return
					case "server error":
						json.NewEncoder(w).Encode(map[string]any{"accepted": 0, "failed_monitors": []int64{2}})
						return
					}
				}
				json.NewEncoder(w).Encode(map[string]int{"accepted": len(batch)})
			}))
			defer srv.Close()
			// Two messages of 4 MiB exceed a batch, so each result is posted alone.
			message := strings.Repeat("x", 4<<20)
			results := []result{{MonitorID: 1, Message: message}, {MonitorID: 2, Message: message}, {MonitorID: 3, Message: message}}
			want := map[int64]bool{1: true, 2: true, 3: true}
			switch scenario {
			case "http failure", "server error":
				want[2] = false
			case "oversized":
				// Raw text fits the limit, but escaped JSON exceeds it.
				results[1].Message = strings.Repeat("\x00", 2<<20)
				want[2] = false
			}
			got := deliver(t, srv, results)
			mu.Lock()
			defer mu.Unlock()
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("acknowledged %v after posting %v, want %v", got, received, want)
			}
			wantPosted := []int64{1, 2, 3}
			if scenario == "oversized" {
				wantPosted = []int64{1, 3}
			}
			if !reflect.DeepEqual(received, wantPosted) {
				t.Fatalf("posted %v, want %v", received, wantPosted)
			}
		})
	}
}

func TestDecodeJobsBoundsAndEnvelope(t *testing.T) {
	valid := `{"jobs":[{"id":1,"config_revision":2}]}`
	for _, tc := range []struct {
		name  string
		body  string
		limit int64
		ok    bool
	}{
		{"exact limit", valid, int64(len(valid)), true},
		{"over limit", valid, int64(len(valid) - 1), false},
		{"trailing whitespace", valid + " \n", 100, true},
		{"trailing data exceeds limit", valid + strings.Repeat(" ", 100), 100, false},
		{"second envelope", valid + valid, 100, false},
		{"null envelope", "null", 100, false},
		{"trailing garbage", valid + "x", 100, false},
		{"duplicate jobs", `{"jobs":[{"id":1,"config_revision":2},{"id":1,"config_revision":2}]}`, 100, false},
		{"truncated response", valid[:len(valid)-1], 100, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jobs, err := decodeJobs(strings.NewReader(tc.body), tc.limit)
			if (err == nil) != tc.ok || (tc.ok && (len(jobs) != 1 || jobs[0].ConfigRevision != 2)) {
				t.Fatalf("jobs=%v err=%v", jobs, err)
			}
		})
	}
	if jobs, err := decodeJobs(strings.NewReader(`{"jobs":null}`), 100); err != nil || len(jobs) != 0 {
		t.Fatalf("empty server job list was rejected: %v %v", jobs, err)
	}
}
