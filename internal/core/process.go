package core

import (
	"math"
	"strings"
)

// NoControllingTTY is the ControllingTTY value meaning "this process has no
// controlling terminal" (UInt32.max in Swift; NODEV from the kernel).
const NoControllingTTY uint32 = math.MaxUint32

// ProcessRecord is what the process inspector knows about one process.
// A zero-value record has ControllingTTY == 0, which counts as "has a
// terminal": fakes must set NoControllingTTY explicitly.
type ProcessRecord struct {
	PID              int
	PPID             int
	UID              uint32
	Comm             string
	ExecutablePath   string
	WorkingDirectory string
	StartTime        ProcessStartTime
	ControllingTTY   uint32
	Arguments        []string
}

// ExecutableName is the last path component of the executable, falling back
// to the comm name when the path is unknown.
func (r ProcessRecord) ExecutableName() string {
	if i := strings.LastIndexByte(r.ExecutablePath, '/'); i >= 0 {
		return r.ExecutablePath[i+1:]
	}
	if r.ExecutablePath == "" {
		return r.Comm
	}
	return r.ExecutablePath
}

// HasControllingTerminal reports whether the process is attached to a tty.
func (r ProcessRecord) HasControllingTerminal() bool {
	return r.ControllingTTY != NoControllingTTY
}

// ProcessInspecting reads information about processes.
type ProcessInspecting interface {
	// Record returns nil when the process does not exist or cannot be read.
	Record(pid int) *ProcessRecord
	// Descendants returns the pids of the whole process tree below pid,
	// breadth-first. It never includes pid itself.
	Descendants(pid int) []int
}

// ProcessTerminating signals processes. Implementations must be safe for
// concurrent use.
type ProcessTerminating interface {
	Terminate(pid int)
	ForceKill(pid int)
	IsAlive(pid int) bool
}
