package monitor

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/y0f/asura/v4/internal/checker"
	"github.com/y0f/asura/v4/internal/storage"
)

// Job represents a check to be executed.
type Job struct {
	Monitor *storage.Monitor
}

// WorkerResult holds the outcome of a check job, after its conditions.
type WorkerResult struct {
	Monitor *storage.Monitor
	Result  *checker.Result
	Err     error
}

// Pool manages a fixed set of worker goroutines.
type Pool struct {
	workers  int
	registry *checker.Registry
	jobs     <-chan Job
	results  chan<- WorkerResult
	logger   *slog.Logger
}

func NewPool(workers int, registry *checker.Registry, jobs <-chan Job, results chan<- WorkerResult, logger *slog.Logger) *Pool {
	return &Pool{
		workers:  workers,
		registry: registry,
		jobs:     jobs,
		results:  results,
		logger:   logger,
	}
}

func (p *Pool) Run(ctx context.Context) {
	var workers sync.WaitGroup
	for range p.workers {
		workers.Go(func() { p.worker(ctx) })
	}
	<-ctx.Done()
	workers.Wait()
}

func (p *Pool) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-p.jobs:
			p.executeJob(ctx, job)
		}
	}
}

func (p *Pool) executeJob(ctx context.Context, job Job) {
	if ctx.Err() != nil {
		return
	}
	c, err := p.registry.Get(job.Monitor.Type)
	if err != nil {
		p.sendResult(ctx, WorkerResult{
			Monitor: job.Monitor,
			Err:     err,
		})
		return
	}

	timeout := time.Duration(job.Monitor.Timeout) * time.Second
	checkCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	result, err := checker.Run(checkCtx, c, job.Monitor, p.logger)
	if err == nil {
		// Here, because slow conditions may hold up only their own monitor.
		evaluate(job.Monitor, result)
	}
	p.sendResult(ctx, WorkerResult{
		Monitor: job.Monitor,
		Result:  result,
		Err:     err,
	})
}

func (p *Pool) sendResult(ctx context.Context, result WorkerResult) {
	select {
	case p.results <- result:
	case <-ctx.Done():
	}
}
