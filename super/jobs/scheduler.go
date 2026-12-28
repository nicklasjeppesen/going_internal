// -----------------------------------------------------------------------------
// Scheduler
// -----------------------------------------------------------------------------
//
// Scheduler triggers periodic background jobs and ensures that:
// - each job runs on its own loop, at an interval or at fixed times,
// - executions do not overlap,
// - shutdown waits for both ticker loops and active job executions to finish.
//
// package jobs contains background job scheduling utilities.
package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nicklasjeppesen/going_internal/super/logging"
)

// Scheduler manages the lifecycle of periodic jobs.
type Scheduler struct {

	// ctx is cancelled when Stop is called. All ticker loops and jobs
	// should observe this context and exit gracefully.
	ctx context.Context

	// cancel stops the scheduler and signals all managed goroutines to shut down.
	cancel context.CancelFunc

	// scheduler tracks the ticker goroutines created by CreateJob.
	scheduler sync.WaitGroup

	// jobs tracks individual job executions that are currently in flight.
	jobs sync.WaitGroup
}

// Create a new instance of a Scheduler.
func New() *Scheduler {
	ctx, cancel := context.WithCancel(context.Background())
	return &Scheduler{
		ctx:    ctx,
		cancel: cancel,
	}
}

// CreateJob registers a job and starts its scheduling loop immediately. The job
// is triggered every Interval, or at the times of At.
//
// A new execution will not start while a previous one is still running. A job
// that panics is logged and triggered again the next time.
//
// Returns an error when the job doesn't have either an Interval or an At.
func (s *Scheduler) CreateJob(job Job) error {
	if job.Runner == nil {
		return fmt.Errorf("job %q has no Runner", job.Title)
	}
	if job.At != nil && job.Interval != 0 {
		return fmt.Errorf("job %q has both an Interval and an At, use one of them", job.Title)
	}
	if job.At == nil && job.Interval <= 0 {
		return fmt.Errorf("job %q needs an Interval or an At", job.Title)
	}

	job.ctx = s.ctx
	var jobIsRunning atomic.Bool
	s.scheduler.Add(1)
	go func() {
		defer s.scheduler.Done()
		if job.At != nil {
			s.runAtTimes(job, &jobIsRunning)
		} else {
			s.runAtIntervals(job, &jobIsRunning)
		}
	}()

	return nil
}

func (s *Scheduler) runAtIntervals(job Job, jobIsRunning *atomic.Bool) {
	ticker := time.NewTicker(job.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			s.trigger(job, jobIsRunning)
		case <-s.ctx.Done():
			return
		}
	}
}

// longestWait is how long runAtTimes waits before it looks at the clock again.
// A timer doesn't notice that the clock is set or that the computer sleeps.
const longestWait = time.Minute

func (s *Scheduler) runAtTimes(job Job, jobIsRunning *atomic.Bool) {
	next := job.At.Next(time.Now())
	for !next.IsZero() {
		// Round(0) compares with the clock on the wall.
		wait := next.Sub(time.Now().Round(0))
		if wait <= 0 {
			s.trigger(job, jobIsRunning)
			next = job.At.Next(time.Now())
			continue
		}
		timer := time.NewTimer(min(wait, longestWait))
		select {
		case <-timer.C:
		case <-s.ctx.Done():
			timer.Stop()
			return
		}
	}
}

// trigger starts one execution of the job, unless the previous one is still
// running.
func (s *Scheduler) trigger(job Job, jobIsRunning *atomic.Bool) {
	// Guard: do not start a new execution if shutdown was signalled between the
	// ticker firing and reaching this point.
	if s.ctx.Err() != nil {
		return
	}
	if !jobIsRunning.CompareAndSwap(false, true) {
		slog.Warn("job is still running, skipping this time", "job", job.Title)
		return
	}

	// job is a copy, so each execution has its own isolated state.
	var cancel context.CancelFunc
	if job.TerminateAfter != 0 {
		job.ctx, cancel = context.WithTimeout(s.ctx, job.TerminateAfter)
	} else {
		job.ctx, cancel = context.WithCancel(s.ctx)
	}

	// This runs in the scheduling loop, which Stop waits for before it waits
	// for the jobs: Add can't race with that Wait.
	s.jobs.Add(1)
	go func() {
		defer s.jobs.Done()
		defer cancel()
		defer jobIsRunning.Store(false)
		// A panic in a goroutine would otherwise stop the whole app.
		defer func() {
			if recovered := recover(); recovered != nil {
				logging.Panic("job panicked", recovered, debug.Stack(), "job", job.Title)
			}
		}()
		job.Runner(job)
	}()
}

// Stop cancels the scheduler and waits until:
// - all ticker loops have exited,
// - all in-flight jobs have finished.
func (s *Scheduler) Stop() {
	// Signal all goroutines to stop accepting new work.
	s.cancel()

	// Wait for all ticker goroutines to exit. Once this returns, no further
	// calls to s.jobs.Add can occur, making the subsequent Wait safe.
	s.scheduler.Wait()

	// Wait for any job executions that were already in flight.
	s.jobs.Wait()
}
