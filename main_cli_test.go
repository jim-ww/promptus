// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestMain runs main instead of the tests when PROMPTUS_TEST_MAIN is set,
// for the tests that run the binary.
func TestMain(m *testing.M) {
	if args, ok := os.LookupEnv("PROMPTUS_TEST_MAIN"); ok {
		os.Args = append([]string{"promptus"}, strings.Fields(args)...)
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestCLI(t *testing.T) {
	tests := []struct {
		args   string
		code   int
		stdout string // prefix
		stderr string // prefix
	}{
		{"", 2, "", "usage: promptus"},
		{"bogus", 2, "", "usage: promptus"},
		{"init", 2, "", "usage: promptus"},
		{"init zsh", 2, "", "usage: promptus"},
		{"--version", 0, "promptus ", ""},
		{"doctor", 1, "", "promptus doctor: run it in a bash"},
		{"init bash", 0, "# promptus: bash glue", ""},
	}
	for _, tt := range tests {
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "PROMPTUS_TEST_MAIN="+tt.args, "XDG_RUNTIME_DIR="+t.TempDir())
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		code := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		if code != tt.code || !strings.HasPrefix(stdout.String(), tt.stdout) || !strings.HasPrefix(stderr.String(), tt.stderr) {
			t.Errorf("promptus %s: exit %d, stdout %.60q, stderr %.60q", tt.args, code, stdout.String(), stderr.String())
		}
	}
}

func TestInitWithoutRuntimeDir(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	file := filepath.Join(t.TempDir(), "file")
	os.WriteFile(file, nil, 0o600)
	// the runtime dir cannot be created under a file
	cmd.Env = append(os.Environ(), "PROMPTUS_TEST_MAIN=init bash", "XDG_RUNTIME_DIR="+file)
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 1 || !strings.HasPrefix(string(out), "promptus: ") {
		t.Errorf("got %v %q", err, out)
	}
}

func TestPersistExe(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	if got, err := persistExe("/usr/bin/promptus"); got != "/usr/bin/promptus" || err != nil {
		t.Errorf("installed binary: %q %v", got, err)
	}
	build := filepath.Join(t.TempDir(), "go-build123", "exe")
	os.MkdirAll(filepath.Dir(build), 0o700)
	os.WriteFile(build, []byte("binary"), 0o700)
	os.MkdirAll(runtimeDir(), 0o700)
	got, err := persistExe(build)
	if err != nil || got != filepath.Join(runtimeDir(), "promptus") {
		t.Fatalf("got %q %v", got, err)
	}
	if b, _ := os.ReadFile(got); string(b) != "binary" {
		t.Errorf("copied %q", b)
	}
	if _, err := persistExe(filepath.Join(filepath.Dir(build), "gone")); err == nil {
		t.Error("missing binary: no error")
	}
}

func TestDirs(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/u")
	t.Setenv("XDG_STATE_HOME", "/state")
	if got := runtimeDir(); got != "/run/u/promptus" {
		t.Errorf("runtimeDir %q", got)
	}
	if got := stateDir(); got != "/state/promptus" {
		t.Errorf("stateDir %q", got)
	}
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "/home/u")
	t.Setenv("XDG_CACHE_HOME", "")
	if got := runtimeDir(); got != "/home/u/.cache/promptus" {
		t.Errorf("runtimeDir without XDG_RUNTIME_DIR: %q", got)
	}
	if got := stateDir(); got != "/home/u/.local/state/promptus" {
		t.Errorf("stateDir without XDG_STATE_HOME: %q", got)
	}
	t.Setenv("HOME", "")
	if got := runtimeDir(); !strings.HasPrefix(got, os.TempDir()+"/promptus-") {
		t.Errorf("runtimeDir without a home: %q", got)
	}
}

func TestCommandSetAll(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "prog"), nil, 0o755)
	os.WriteFile(filepath.Join(dir, "cd"), nil, 0o755)
	os.Mkdir(filepath.Join(dir, "sub"), 0o755)
	var c commandSet
	c.setPath(dir)
	c.shell = map[string]bool{"cd": true, "alias1": true}
	c.changed = true
	if got, want := c.all(), []string{"alias1", "cd", "prog"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	c.shell["new"] = true // not seen until marked changed
	if got := c.all(); len(got) != 3 {
		t.Errorf("got %q", got)
	}
}
