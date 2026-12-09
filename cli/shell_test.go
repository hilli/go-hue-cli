package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

// Use this test binary as the CLI subprocess, avoiding a nested Go build or
// module downloads after HOME has been isolated for the fake bridge.
func TestShellCLIProcess(t *testing.T) {
	if os.Getenv("HUE_SHELL_TEST_CLI") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			if err := Execute(context.Background(), os.Args[i+1:], os.Stdout, os.Stderr); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.Exit(0)
		}
	}
	os.Exit(2)
}

func TestInteractiveShellCompletion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("interactive completion tests require Unix pseudo-terminals")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("interactive completion needs python3's standard-library PTY support")
	}
	// Resolve version-manager shims before isolating HOME for the fake bridge.
	resolved, err := exec.Command(python, "-c", "import sys; print(sys.executable)").Output()
	if err != nil {
		t.Fatal(err)
	}
	python = strings.TrimSpace(string(resolved))
	for _, shell := range []string{"bash", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			executable, err := exec.LookPath(shell)
			if err != nil {
				t.Skip(shell + " is not installed")
			}
			helper := ""
			if shell == "bash" {
				for _, path := range []string{os.Getenv("HUE_BASH_COMPLETION"), "/usr/share/bash-completion/bash_completion", "/opt/homebrew/share/bash-completion/bash_completion", "/opt/homebrew/etc/bash_completion"} {
					if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
						helper = path
						break
					}
				}
				if helper == "" {
					t.Skip("install bash-completion or set HUE_BASH_COMPLETION to its bash_completion file")
				}
			}
			var puts atomic.Int32
			var paths []string
			namedBridge(t, &puts, &paths)
			directory := t.TempDir()
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			wrapper := "#!/bin/sh\nexec " + shellQuote(binary) + " -test.run=^TestShellCLIProcess$ -- \"$@\"\n"
			if err := os.WriteFile(filepath.Join(directory, "hue-cli"), []byte(wrapper), 0o700); err != nil {
				t.Fatal(err)
			}
			script, _, err := call(t, "completion", shell)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(directory, "completion"), []byte(script), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("HUE_SHELL_TEST_CLI", "1")
			t.Setenv("PATH", directory+string(os.PathListSeparator)+os.Getenv("PATH"))
			cmd := exec.Command(python, "testdata/shell_completion.py", shell, executable, directory, helper)
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("real %s completion: %v\n%s", shell, err, output)
			}
			t.Log(string(output))
			if puts.Load() != 0 {
				t.Fatal("completion wrote to the bridge")
			}
		})
	}
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

func TestHumanOutputWriterErrors(t *testing.T) {
	var puts atomic.Int32
	var paths []string
	namedBridge(t, &puts, &paths)
	for _, args := range [][]string{{"scenes", "list"}, {"lights", "get", "Entre skohylde"}, {"lights", "set", "Entre skohylde", "--on", "false"}} {
		if err := Execute(context.Background(), args, failingWriter{}, io.Discard); err == nil {
			t.Fatalf("ignored output error: %v", args)
		}
	}
}
