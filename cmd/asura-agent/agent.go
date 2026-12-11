package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/y0f/asura/v4/internal/checker"
	"github.com/y0f/asura/v4/internal/model"
)

const (
	// dueSlack absorbs poll jitter, so a monitor whose interval equals the
	// poll interval is not skipped on every other poll.
	dueSlack = 2 * time.Second

	// resultFlushInterval is how long a result waits for others to share its
	// request while more checks are under way.
	resultFlushInterval = 2 * time.Second

	maxJobsBytes        = 32 << 20
	maxResultBatchBytes = 8 << 20 // Below the server's 10 MiB request limit.
)

// agent polls the server for jobs, runs each one when its monitor interval
// has elapsed, and posts the results.
//
// The fields from runs on are owned by the goroutine in run. Polls, checks and
// posts run in goroutines of their own and report back over the channels, so
// none of them delays another.
type agent struct {
	client        *http.Client
	server        string
	token         string
	registry      *checker.Registry
	logger        *slog.Logger
	concurrency   int
	flushInterval time.Duration
	now           func() time.Time

	fetched  chan fetchOutcome
	finished chan result
	posted   chan postOutcome

	runs     map[int64]checkRun // latest check of each monitor
	queue    []job              // due, not started yet
	running  int                // checks whose result was not received yet
	fetching bool
	posting  bool
	batch    resultBatch
	overflow *encodedResult   // did not fit in batch
	flush    <-chan time.Time // fires when batch has waited long enough
	flushDue bool
}

// checkRun is the state of a monitor's latest check. An observation is posted
// at most once: a monitor whose result the server failed to store is checked
// again on the next poll.
type checkRun struct {
	started      time.Time
	revision     int64
	pending      bool // being checked or awaiting acknowledgement
	acknowledged bool
}

type fetchOutcome struct {
	jobs []job
	err  error
}

type postOutcome struct {
	monitorIDs []int64
	rejected   int
	failed     []int64
	err        error
}

func newAgent(client *http.Client, server, token string, registry *checker.Registry, logger *slog.Logger) *agent {
	// The control-plane token belongs to the configured endpoint. Copy the
	// client so enforcing this boundary does not change a caller's transport.
	controlClient := *client
	controlClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return errors.New("agent server redirects are not allowed")
	}
	return &agent{
		client:        &controlClient,
		server:        server,
		token:         token,
		registry:      registry,
		logger:        logger,
		concurrency:   10,
		flushInterval: resultFlushInterval,
		now:           time.Now,
		fetched:       make(chan fetchOutcome),
		finished:      make(chan result),
		posted:        make(chan postOutcome),
		runs:          make(map[int64]checkRun),
	}
}

// run polls at once and then on every tick, until ctx ends. If ticks is closed
// it returns when all outstanding work is done.
func (a *agent) run(ctx context.Context, ticks <-chan time.Time) {
	var work sync.WaitGroup
	defer work.Wait()

	a.startFetch(ctx, &work)
	for ticks != nil || a.busy() {
		a.startChecks(ctx, &work)
		a.startPost(ctx, &work)

		finished := a.finished
		if a.overflow != nil {
			// The server is slower than the checks. Leaving results with the
			// checks holds back new ones.
			finished = nil
		}

		select {
		case <-ctx.Done():
			return
		case _, open := <-ticks:
			if !open {
				ticks = nil
				continue
			}
			a.startFetch(ctx, &work)
		case outcome := <-a.fetched:
			a.enqueue(outcome)
		case r := <-finished:
			a.collect(r)
		case <-a.flush:
			a.flush, a.flushDue = nil, true
		case outcome := <-a.posted:
			a.settle(outcome)
		}
	}
}

func (a *agent) busy() bool {
	return a.fetching || a.posting || a.checking() || !a.batch.empty()
}

func (a *agent) checking() bool {
	return a.running > 0 || len(a.queue) > 0
}

func (a *agent) startFetch(ctx context.Context, work *sync.WaitGroup) {
	if a.fetching {
		return
	}
	a.fetching = true
	work.Go(func() {
		jobs, err := fetchJobs(ctx, a.client, a.server, a.token)
		send(ctx, a.fetched, fetchOutcome{jobs, err})
	})
}

// enqueue replaces the queue with the jobs that are due now, so checks that
// have not started yet use current configuration and revoked ones are dropped.
func (a *agent) enqueue(outcome fetchOutcome) {
	a.fetching = false
	if outcome.err != nil {
		a.logger.Error("fetch jobs failed", "error", outcome.err)
		return
	}

	now := a.now()
	offered := make(map[int64]bool, len(outcome.jobs))
	a.queue = nil
	for _, j := range outcome.jobs {
		offered[j.ID] = true
		if a.due(j, now) {
			a.queue = append(a.queue, j)
		}
	}
	// Checked longest ago first, or the tail would never run when the agent
	// cannot keep up.
	slices.SortStableFunc(a.queue, func(x, y job) int {
		return a.runs[x.ID].started.Compare(a.runs[y.ID].started)
	})
	for id, run := range a.runs {
		if !offered[id] && !run.pending {
			delete(a.runs, id)
		}
	}
	if len(a.queue) > 0 {
		a.logger.Info("running checks", "count", len(a.queue))
	}
}

// due reports whether j should be checked now, given its interval.
func (a *agent) due(j job, now time.Time) bool {
	run := a.runs[j.ID]
	if run.pending {
		return false
	}
	return !run.acknowledged || run.revision != j.ConfigRevision ||
		now.Sub(run.started)+dueSlack >= time.Duration(j.Interval)*time.Second
}

func (a *agent) startChecks(ctx context.Context, work *sync.WaitGroup) {
	for a.running < max(a.concurrency, 1) && len(a.queue) > 0 {
		j := a.queue[0]
		a.queue = a.queue[1:]

		started := a.now().UTC()
		c, err := a.registry.Get(j.Type)
		a.runs[j.ID] = checkRun{started: started, revision: j.ConfigRevision, pending: err == nil}
		if err != nil {
			a.logger.Warn("unsupported monitor type", "type", j.Type, "monitor", j.ID)
			continue
		}
		a.running++
		work.Go(func() { send(ctx, a.finished, a.check(ctx, c, j, started)) })
	}
}

// collect adds a finished check to the batch. A result too large for any
// request is reported and dropped; it must not block those of other monitors.
func (a *agent) collect(r result) {
	a.running--
	encoded, err := encodeResult(r)
	if err != nil {
		a.logger.Error("result dropped", "monitor", r.MonitorID, "error", err)
		a.finishRun(r.MonitorID, false)
		return
	}
	a.addToBatch(encoded)
}

func (a *agent) addToBatch(r encodedResult) {
	if !a.batch.add(r) {
		a.overflow = &r
		return
	}
	if a.flush == nil && !a.flushDue {
		a.flush = time.After(a.flushInterval)
	}
}

// startPost submits the batch when it is full, has waited long enough, or has
// nothing left to wait for.
func (a *agent) startPost(ctx context.Context, work *sync.WaitGroup) {
	ready := a.flushDue || a.overflow != nil || !a.checking()
	if a.posting || a.batch.empty() || !ready {
		return
	}
	batch := a.batch
	a.posting = true
	a.batch, a.flush, a.flushDue = resultBatch{}, nil, false
	work.Go(func() {
		rejected, failed, err := postResultBatch(ctx, a.client, a.server, a.token, batch.json(), len(batch.monitorIDs))
		send(ctx, a.posted, postOutcome{batch.monitorIDs, rejected, failed, err})
	})

	if r := a.overflow; r != nil {
		a.overflow = nil
		a.addToBatch(*r)
	}
}

func (a *agent) settle(outcome postOutcome) {
	a.posting = false
	for _, id := range outcome.monitorIDs {
		a.finishRun(id, outcome.err == nil && !slices.Contains(outcome.failed, id))
	}
	if outcome.err != nil {
		a.logger.Error("post results failed", "error", outcome.err)
		// Results have nowhere to go. The next poll offers these jobs again.
		a.queue = nil
		return
	}
	if outcome.rejected > 0 {
		a.logger.Warn("server rejected results", "count", outcome.rejected)
	}
	if len(outcome.failed) > 0 {
		a.logger.Warn("server failed to store results", "monitors", outcome.failed)
	}
	a.logger.Info("results posted", "count", len(outcome.monitorIDs))
}

func (a *agent) finishRun(monitorID int64, acknowledged bool) {
	run := a.runs[monitorID]
	run.pending, run.acknowledged = false, acknowledged
	a.runs[monitorID] = run
}

// send delivers v unless ctx ends first, when nobody receives it anymore.
func send[T any](ctx context.Context, ch chan<- T, v T) {
	if ctx.Err() != nil {
		return
	}
	select {
	case ch <- v:
	case <-ctx.Done():
	}
}

func (a *agent) check(ctx context.Context, c checker.Checker, j job, started time.Time) result {
	mon := &model.Monitor{
		ID:         j.ID,
		Name:       j.Name,
		Type:       j.Type,
		Target:     j.Target,
		Timeout:    j.Timeout,
		Settings:   j.Settings,
		Assertions: j.Assertions,
	}

	checkCtx, cancel := context.WithTimeout(ctx, time.Duration(j.Timeout)*time.Second+5*time.Second)
	defer cancel()
	res, err := checker.Run(checkCtx, c, mon, a.logger)
	if err != nil {
		return result{MonitorID: j.ID, ConfigRevision: j.ConfigRevision, Status: "down", Message: err.Error(), CheckedAt: started}
	}
	out := result{
		ConfigRevision:  j.ConfigRevision,
		MonitorID:       j.ID,
		Status:          res.Status,
		ResponseTime:    res.ResponseTime,
		StatusCode:      res.StatusCode,
		Message:         res.Message,
		BodyHash:        res.BodyHash,
		CertFingerprint: res.CertFingerprint,
		CheckedAt:       started,
	}
	// The server evaluates dns_record assertions against these records.
	if len(res.DNSRecords) > 0 {
		b, _ := json.Marshal(res.DNSRecords)
		out.DNSRecords = string(b)
	}
	return out
}

type encodedResult struct {
	monitorID int64
	json      []byte
}

func encodeResult(r result) (encodedResult, error) {
	// JSON may expand each byte by up to six characters. Reject raw values
	// already beyond the budget before allocating their encoded form.
	size := len(r.Message) + len(r.DNSRecords) + len(r.BodyHash) + len(r.CertFingerprint) + len(r.Status)
	if size <= maxResultBatchBytes {
		encoded, err := json.Marshal(r)
		if err != nil {
			return encodedResult{}, fmt.Errorf("encode result: %w", err)
		}
		size = len(encoded) + len("[]")
		if size <= maxResultBatchBytes {
			return encodedResult{r.MonitorID, encoded}, nil
		}
	}
	return encodedResult{}, fmt.Errorf("result exceeds the %d-byte request limit", maxResultBatchBytes)
}

// resultBatch is a request body under construction: a JSON array of results.
type resultBatch struct {
	body       []byte // without the closing bracket
	monitorIDs []int64
}

func (b *resultBatch) empty() bool { return len(b.monitorIDs) == 0 }

// add appends a result, unless that would exceed the request limit.
func (b *resultBatch) add(r encodedResult) bool {
	if len(b.body)+len(r.json)+len("[]") > maxResultBatchBytes {
		return false
	}
	separator := byte(',')
	if b.empty() {
		separator = '['
	}
	b.body = append(b.body, separator)
	b.body = append(b.body, r.json...)
	b.monitorIDs = append(b.monitorIDs, r.monitorID)
	return true
}

func (b *resultBatch) json() []byte { return append(b.body, ']') }
