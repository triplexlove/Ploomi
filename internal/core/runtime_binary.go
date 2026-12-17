package core

import (
	"debug/buildinfo"
	"sync"
)

// binaryRuntimes remembers what compiled executables are written in, keyed by
// path. Reading the build info of a Go binary costs only the file header, but
// the scan runs every few seconds, so it is done once per path.
var binaryRuntimes sync.Map // executable path -> runtime key ("" when unknown)

// CompiledRuntime returns the runtime key of a compiled executable by looking
// at the file itself, or "" when it is not one Ploomi recognises. Interpreter
// names (node, python, ...) are classified by the rules; this is for programs
// whose name says nothing about what they were written in, such as a Go
// binary called "gosrv".
func CompiledRuntime(executablePath string) string {
	if executablePath == "" {
		return ""
	}
	if cached, ok := binaryRuntimes.Load(executablePath); ok {
		return cached.(string)
	}
	runtime := ""
	// Go executables carry their toolchain version in a load command / section.
	if info, err := buildinfo.ReadFile(executablePath); err == nil && info.GoVersion != "" {
		runtime = "go"
	}
	binaryRuntimes.Store(executablePath, runtime)
	return runtime
}
