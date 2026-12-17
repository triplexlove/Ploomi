//go:build darwin

package core

// Native access to process information on macOS, mirroring
// NativeProcessInspector.swift: proc_pidinfo / proc_pidpath /
// proc_listchildpids / sysctl(KERN_PROCARGS2).

/*
#include <errno.h>
#include <libproc.h>
#include <sys/proc_info.h>
#include <sys/sysctl.h>
#include <unistd.h>
*/
import "C"

import (
	"bytes"
	"encoding/binary"
	"errors"
	"syscall"
	"unicode/utf8"
	"unsafe"
)

// NativeProcessInspector reads process information through the kernel's
// proc_pidinfo family. The zero value is ready to use.
type NativeProcessInspector struct{}

func NewNativeProcessInspector() *NativeProcessInspector {
	return &NativeProcessInspector{}
}

// Record returns the record of a process, or nil when it does not exist or
// the basic info cannot be read.
func (NativeProcessInspector) Record(pid int) *ProcessRecord {
	if pid <= 0 {
		return nil
	}

	var bsd C.struct_proc_bsdinfo
	if C.proc_pidinfo(C.int(pid), C.PROC_PIDTBSDINFO, 0, unsafe.Pointer(&bsd), C.int(unsafe.Sizeof(bsd))) <= 0 {
		return nil
	}
	comm := cArrayString(unsafe.Pointer(&bsd.pbi_comm), C.MAXCOMLEN)

	var pathInfo C.struct_proc_vnodepathinfo
	cwd := ""
	if C.proc_pidinfo(C.int(pid), C.PROC_PIDVNODEPATHINFO, 0, unsafe.Pointer(&pathInfo), C.int(unsafe.Sizeof(pathInfo))) > 0 {
		cwd = cArrayString(unsafe.Pointer(&pathInfo.pvi_cdir.vip_path), C.MAXPATHLEN)
	}

	// PROC_PIDPATHINFO_MAXSIZE = 4 * MAXPATHLEN
	exeBuffer := make([]C.char, C.PROC_PIDPATHINFO_MAXSIZE)
	exePath := ""
	if n := C.proc_pidpath(C.int(pid), unsafe.Pointer(&exeBuffer[0]), C.uint32_t(len(exeBuffer))); n > 0 && exeBuffer[0] != 0 {
		exePath = C.GoString(&exeBuffer[0])
	}

	return &ProcessRecord{
		PID:              pid,
		PPID:             int(bsd.pbi_ppid),
		UID:              uint32(bsd.pbi_uid),
		Comm:             comm,
		ExecutablePath:   exePath,
		WorkingDirectory: cwd,
		StartTime: ProcessStartTime{
			Seconds:      uint64(bsd.pbi_start_tvsec),
			Microseconds: uint64(bsd.pbi_start_tvusec),
		},
		ControllingTTY: uint32(bsd.e_tdev),
		Arguments:      processArguments(pid),
	}
}

// Descendants returns the pids of the whole process tree below pid,
// breadth-first, each pid once.
func (NativeProcessInspector) Descendants(pid int) []int {
	if pid <= 0 {
		return []int{}
	}
	seen := map[int]bool{pid: true}
	order := []int{}
	queue := []int{pid}

	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, child := range directChildren(current) {
			if child > 0 && !seen[child] {
				seen[child] = true
				order = append(order, child)
				queue = append(queue, child)
			}
		}
	}
	return order
}

// directChildren lists the direct children of a process.
func directChildren(pid int) []int {
	estimate := int(C.proc_listchildpids(C.int(pid), nil, 0))
	capacity := max(estimate+16, 64)
	for range 3 {
		buffer := make([]C.int, capacity)
		count := int(C.proc_listchildpids(
			C.int(pid), unsafe.Pointer(&buffer[0]), C.int(capacity*int(unsafe.Sizeof(buffer[0]))),
		))
		if count <= 0 {
			return []int{}
		}
		// proc_listchildpids returns the number of pids written (not bytes).
		if count >= capacity {
			capacity = count*2 + 16
			continue
		}
		children := make([]int, 0, count)
		for _, child := range buffer[:count] {
			if child > 0 {
				children = append(children, int(child))
			}
		}
		return children
	}
	return []int{}
}

// processArguments reads argv through sysctl(KERN_PROCARGS2). Layout: argc
// (int32), the executable path, zero padding, then argc NUL-terminated
// arguments.
func processArguments(pid int) []string {
	mib := []C.int{C.CTL_KERN, C.KERN_PROCARGS2, C.int(pid)}
	var size C.size_t
	if C.sysctl(&mib[0], C.u_int(len(mib)), nil, &size, nil, 0) != 0 || size == 0 {
		return nil
	}

	buffer := make([]byte, int(size))
	actual := size
	if C.sysctl(&mib[0], C.u_int(len(mib)), unsafe.Pointer(&buffer[0]), &actual, nil, 0) != 0 || int(actual) <= 4 {
		return nil
	}

	argc := int32(binary.LittleEndian.Uint32(buffer[:4]))
	if argc <= 0 {
		return nil
	}

	n := int(actual)
	index := 4
	// Skip the executable path.
	for index < n && buffer[index] != 0 {
		index++
	}
	// Skip the padding.
	for index < n && buffer[index] == 0 {
		index++
	}

	var result []string
	for len(result) < int(argc) && index < n {
		start := index
		for index < n && buffer[index] != 0 {
			index++
		}
		if index > start && utf8.Valid(buffer[start:index]) {
			result = append(result, string(buffer[start:index]))
		}
		index++
	}
	return result
}

// cArrayString converts a fixed-size, NUL-terminated C character array to a
// Go string, replacing invalid UTF-8 like String(decoding:as:).
func cArrayString(p unsafe.Pointer, length int) string {
	b := C.GoBytes(p, C.int(length))
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

// SystemProcessTerminator signals real processes. The zero value is ready to
// use and is safe for concurrent use.
type SystemProcessTerminator struct{}

func NewSystemProcessTerminator() *SystemProcessTerminator {
	return &SystemProcessTerminator{}
}

// Terminate sends SIGTERM.
func (SystemProcessTerminator) Terminate(pid int) {
	_ = syscall.Kill(pid, syscall.SIGTERM)
}

// ForceKill sends SIGKILL.
func (SystemProcessTerminator) ForceKill(pid int) {
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

// IsAlive reports whether the process exists and is not a zombie.
func (SystemProcessTerminator) IsAlive(pid int) bool {
	var bsd C.struct_proc_bsdinfo
	result := C.proc_pidinfo(C.int(pid), C.PROC_PIDTBSDINFO, 0, unsafe.Pointer(&bsd), C.int(unsafe.Sizeof(bsd)))
	if result > 0 {
		const zombieStatus = 5 // SZOMB
		return uint32(bsd.pbi_status) != zombieStatus
	}
	if err := syscall.Kill(pid, 0); err == nil {
		return true
	} else if errors.Is(err, syscall.EPERM) {
		return true
	}
	return false
}
