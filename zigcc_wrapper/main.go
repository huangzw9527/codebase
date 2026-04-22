package main

import (
	"os"
	"os/exec"
	"strings"
)

// Wraps zig cc targeting Linux, adapting flags for Zig 0.16+ compatibility.
// go-nvml injects --unresolved-symbols=ignore-in-object-files (relying on runtime NVML loading)
// but Zig's linker doesn't support that flag. We drop it and instead link against a
// pre-built stub libnvidia-ml.so so all NVML symbols are satisfied at build time.
// At runtime on the GPU server, the real libnvidia-ml.so overrides the stub.

const zigExe = `C:\Users\ROG\AppData\Local\Microsoft\WinGet\Packages\zig.zig_Microsoft.Winget.Source_8wekyb3d8bbwe\zig-x86_64-windows-0.16.0\zig.exe`
const stubLibDir = `D:\codebase`

var dropArgs = []string{
	"--unresolved-symbols",
}

func main() {
	base := []string{"cc", "-target", "x86_64-linux-gnu"}

	isLinkPhase := true
	for _, arg := range os.Args[1:] {
		if arg == "-c" {
			isLinkPhase = false
			break
		}
	}

	filtered := make([]string, 0, len(os.Args)+4)
	for _, arg := range os.Args[1:] {
		skip := false
		for _, bad := range dropArgs {
			if strings.Contains(arg, bad) {
				skip = true
				break
			}
		}
		if !skip {
			filtered = append(filtered, arg)
		}
	}

	// Link against the stub libnvidia-ml.so; satisfied symbols let Zig link without errors.
	// The real libnvidia-ml.so on the GPU server replaces these stubs at runtime.
	if isLinkPhase {
		filtered = append(filtered, "-L"+stubLibDir, "-lnvidia-ml")
	}

	cmd := exec.Command(zigExe, append(base, filtered...)...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			os.Exit(exit.ExitCode())
		}
		os.Exit(1)
	}
}
