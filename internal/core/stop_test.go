package core

import (
	"context"
	"slices"
	"testing"
	"time"
)

// Port of StopTests.

func newTestStopper(inspector *fakeProcessInspector, terminator ProcessTerminating) *ServiceStopper {
	return &ServiceStopper{
		Processes:    inspector,
		Terminator:   terminator,
		CurrentUID:   501,
		PollInterval: 100 * time.Millisecond,
		GracePeriod:  300 * time.Millisecond,
		KillWait:     200 * time.Millisecond,
		Sleep:        noSleep,
	}
}

var startedAt100 = ProcessStartTime{Seconds: 100}

func TestStopStaleWhenStartTimeMismatch(t *testing.T) {
	inspector := newFakeInspector()
	inspector.add(recordSpec{pid: 100, ppid: 1, uid: 501, start: 100})
	terminator := newFakeTerminator([]int{100})
	stopper := newTestStopper(inspector, terminator)

	outcome := stopper.Stop(context.Background(), 100, ProcessStartTime{Seconds: 999})
	if outcome != StopOutcomeNotFound {
		t.Errorf("outcome = %q, want notFound (stale)", string(outcome))
	}
	if terminated, killed := terminator.calls(); len(terminated) != 0 || len(killed) != 0 {
		t.Errorf("signalled %v / %v, want nothing", terminated, killed)
	}
}

func TestStopStaleWhenRecordMissingOrUIDDiffers(t *testing.T) {
	terminator := newFakeTerminator([]int{100})

	empty := newTestStopper(newFakeInspector(), terminator)
	if outcome := empty.Stop(context.Background(), 100, startedAt100); outcome != StopOutcomeNotFound {
		t.Errorf("missing record: outcome = %q, want notFound", string(outcome))
	}

	inspector := newFakeInspector()
	inspector.add(recordSpec{pid: 100, ppid: 1, uid: 999, start: 100})
	wrongUID := newTestStopper(inspector, terminator)
	if outcome := wrongUID.Stop(context.Background(), 100, startedAt100); outcome != StopOutcomeNotFound {
		t.Errorf("other user: outcome = %q, want notFound", string(outcome))
	}
	if terminated, _ := terminator.calls(); len(terminated) != 0 {
		t.Errorf("signalled %v, want nothing", terminated)
	}
}

func TestStopProcessTreeAndSkipsOtherUsers(t *testing.T) {
	inspector := newFakeInspector()
	inspector.add(recordSpec{pid: 100, ppid: 1, uid: 501, start: 100, children: []int{101, 102}})
	inspector.add(recordSpec{pid: 101, ppid: 100, uid: 501, start: 101})
	inspector.add(recordSpec{pid: 102, ppid: 100, uid: 999, start: 102})

	terminator := newFakeTerminator([]int{100, 101, 102})
	stopper := newTestStopper(inspector, terminator)

	outcome := stopper.Stop(context.Background(), 100, startedAt100)
	if outcome != StopOutcomeStopped {
		t.Errorf("outcome = %q, want stopped", string(outcome))
	}
	terminated, killed := terminator.calls()
	slices.Sort(terminated)
	if !slices.Equal(terminated, []int{100, 101}) {
		t.Errorf("terminated %v, want [100 101] (102 belongs to another user)", terminated)
	}
	if len(killed) != 0 {
		t.Errorf("force killed %v, want nothing", killed)
	}
}

func TestStopIgnoresTermAndEscalatesToKill(t *testing.T) {
	inspector := newFakeInspector()
	inspector.add(recordSpec{pid: 100, ppid: 1, uid: 501, start: 100, children: []int{101}})
	inspector.add(recordSpec{pid: 101, ppid: 100, uid: 501, start: 101})

	terminator := newFakeTerminator([]int{100, 101}, 101)
	stopper := newTestStopper(inspector, terminator)

	outcome := stopper.Stop(context.Background(), 100, startedAt100)
	if outcome != StopOutcomeStopped {
		t.Errorf("outcome = %q, want stopped", string(outcome))
	}
	terminated, killed := terminator.calls()
	slices.Sort(terminated)
	if !slices.Equal(terminated, []int{100, 101}) {
		t.Errorf("terminated %v, want [100 101]", terminated)
	}
	if !slices.Equal(killed, []int{101}) {
		t.Errorf("force killed %v, want [101]", killed)
	}
}

// immortalTerminator records the signals but never lets a process die.
type immortalTerminator struct {
	terminated []int
	killed     []int
}

func (i *immortalTerminator) Terminate(pid int) { i.terminated = append(i.terminated, pid) }
func (i *immortalTerminator) ForceKill(pid int) { i.killed = append(i.killed, pid) }
func (i *immortalTerminator) IsAlive(int) bool  { return true }

// A process that survives SIGKILL is reported, not claimed as stopped.
func TestStopTimesOutWhenNothingDies(t *testing.T) {
	inspector := newFakeInspector()
	inspector.add(recordSpec{pid: 100, ppid: 1, uid: 501, start: 100})
	terminator := &immortalTerminator{}
	stopper := newTestStopper(inspector, terminator)

	if outcome := stopper.Stop(context.Background(), 100, startedAt100); outcome != StopOutcomeTimeout {
		t.Errorf("outcome = %q, want timeout", string(outcome))
	}
	if !slices.Equal(terminator.killed, []int{100}) {
		t.Errorf("force killed %v, want [100]", terminator.killed)
	}
}

// Cancelling the context cuts the wait short.
func TestStopAbortsWhenContextIsCancelled(t *testing.T) {
	inspector := newFakeInspector()
	inspector.add(recordSpec{pid: 100, ppid: 1, uid: 501, start: 100})
	terminator := newFakeTerminator([]int{100}, 100)
	stopper := newTestStopper(inspector, terminator)
	ctx, cancel := context.WithCancel(context.Background())
	stopper.Sleep = func(context.Context, time.Duration) error {
		cancel()
		return context.Canceled
	}

	if outcome := stopper.Stop(ctx, 100, startedAt100); outcome != StopOutcomeTimeout {
		t.Errorf("outcome = %q, want timeout", string(outcome))
	}
}
