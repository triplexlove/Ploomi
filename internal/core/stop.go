package core

import (
	"context"
	"os"
	"time"
)

// StopOutcome is the result of stopping one service.
type StopOutcome string

const (
	// StopOutcomeStopped: every process of the service is gone.
	StopOutcomeStopped StopOutcome = "stopped"
	// StopOutcomeTimeout: some processes were still alive when the waits ran
	// out (Swift: partiallyStopped), or the stop was cut short.
	StopOutcomeTimeout StopOutcome = "timeout"
	// StopOutcomeNotFound: the service no longer exists as identified; the
	// process exited or its identity changed (Swift: stale).
	StopOutcomeNotFound StopOutcome = "notFound"
	// StopOutcomeFailed: the stop could not be carried out (e.g. docker stop
	// failed). Monitor.StopError returns the underlying error.
	StopOutcomeFailed StopOutcome = "failed"
)

// Error returns a message when the outcome is StopOutcomeFailed, and ""
// otherwise, so that StopOutcome satisfies the error interface only in a
// meaningful way for failures.
func (o StopOutcome) Error() string {
	if o == StopOutcomeFailed {
		return "停止失败"
	}
	return ""
}

// IsSuccess reports whether the service was stopped completely.
func (o StopOutcome) IsSuccess() bool {
	return o == StopOutcomeStopped
}

// ServiceStopper stops the process tree of a service: it verifies the
// identity (uid + start time), sends SIGTERM to the service pid and its
// descendants, waits for the grace period, then SIGKILLs what is left. It
// never signals ancestors, so the terminal or AI session survives.
type ServiceStopper struct {
	Processes    ProcessInspecting
	Terminator   ProcessTerminating
	CurrentUID   uint32
	PollInterval time.Duration
	GracePeriod  time.Duration
	KillWait     time.Duration
	// Sleep waits for a duration; returning an error aborts the wait.
	Sleep func(ctx context.Context, d time.Duration) error
}

// NewServiceStopper builds a stopper for the current user with the Swift
// defaults: poll 0.1 s, grace 5 s, kill wait 1 s.
func NewServiceStopper(processes ProcessInspecting, terminator ProcessTerminating) *ServiceStopper {
	return &ServiceStopper{
		Processes:    processes,
		Terminator:   terminator,
		CurrentUID:   uint32(os.Getuid()),
		PollInterval: 100 * time.Millisecond,
		GracePeriod:  5 * time.Second,
		KillWait:     time.Second,
		Sleep:        sleepContext,
	}
}

// Stop stops the process tree rooted at pid. expectedStartTime is the start
// time recorded in the snapshot; when it no longer matches, nothing is
// signalled and StopOutcomeNotFound is returned.
func (s *ServiceStopper) Stop(ctx context.Context, pid int, expectedStartTime ProcessStartTime) StopOutcome {
	// 1. Identity check: uid and start time must match the snapshot.
	root := s.Processes.Record(pid)
	if root == nil || root.UID != s.CurrentUID || root.StartTime != expectedStartTime {
		return StopOutcomeNotFound
	}

	// 2. Collect the process tree right now; keep only processes of the same user.
	targets := []int{pid}
	seen := map[int]bool{pid: true}
	for _, descendant := range s.Processes.Descendants(pid) {
		if seen[descendant] {
			continue
		}
		seen[descendant] = true
		record := s.Processes.Record(descendant)
		if record == nil || record.UID != s.CurrentUID {
			continue
		}
		targets = append(targets, descendant)
	}

	// 3. SIGTERM
	for _, target := range targets {
		s.terminator().Terminate(target)
	}

	// 4. Wait for the grace period.
	if dead, aborted := s.waitUntilDead(ctx, targets, s.GracePeriod); dead || aborted {
		return outcomeOfAborted(aborted)
	}
	survivors := s.alive(targets)
	if len(survivors) == 0 {
		return StopOutcomeStopped
	}

	// 5. SIGKILL and confirm.
	for _, target := range survivors {
		s.terminator().ForceKill(target)
	}
	if dead, aborted := s.waitUntilDead(ctx, survivors, s.KillWait); dead || aborted {
		return outcomeOfAborted(aborted)
	}
	if len(s.alive(survivors)) > 0 {
		return StopOutcomeTimeout // partiallyStopped
	}
	return StopOutcomeStopped
}

func outcomeOfAborted(aborted bool) StopOutcome {
	if aborted {
		return StopOutcomeTimeout
	}
	return StopOutcomeStopped
}

func (s *ServiceStopper) terminator() ProcessTerminating {
	if s.Terminator != nil {
		return s.Terminator
	}
	return SystemProcessTerminator{}
}

// waitUntilDead polls until every target is dead or the limit is reached.
// It reports whether all targets are dead and whether the wait was aborted.
func (s *ServiceStopper) waitUntilDead(ctx context.Context, targets []int, limit time.Duration) (dead bool, aborted bool) {
	poll := s.PollInterval
	if poll <= 0 {
		poll = time.Millisecond
	}
	waited := time.Duration(0)
	for waited < limit {
		if len(s.alive(targets)) == 0 {
			return true, false
		}
		if err := s.sleep(ctx, poll); err != nil {
			return false, true
		}
		waited += poll
	}
	return len(s.alive(targets)) == 0, false
}

func (s *ServiceStopper) alive(pids []int) []int {
	terminator := s.terminator()
	var alive []int
	for _, pid := range pids {
		if terminator.IsAlive(pid) {
			alive = append(alive, pid)
		}
	}
	return alive
}

func (s *ServiceStopper) sleep(ctx context.Context, d time.Duration) error {
	if s.Sleep != nil {
		return s.Sleep(ctx, d)
	}
	return sleepContext(ctx, d)
}

// sleepContext sleeps for d or until ctx is done.
func sleepContext(ctx context.Context, d time.Duration) error {
	if ctx == nil || ctx.Done() == nil {
		time.Sleep(d)
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
