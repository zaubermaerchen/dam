package main

// This file verifies, on every platform, that --pidfile misuse is a pre-start
// error (exit 2, nothing on stdout, no file) and that the meta-information
// options never create a PID file (SPEC §3.4, §7, §9).

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPidfileMisuseIsPreStartError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dam.pid")
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"duplicate":             {[]string{"--pidfile", path, "--pidfile=" + path, "duration:0s"}, "--pidfile may only be specified once"},
		"empty":                 {[]string{"--pidfile=", "duration:0s"}, "--pidfile requires a non-empty path"},
		"empty separate":        {[]string{"--pidfile", "", "duration:0s"}, "--pidfile requires a non-empty path"},
		"missing value":         {[]string{"duration:0s", "--pidfile"}, "missing value for --pidfile"},
		"with bad option":       {[]string{"--pidfile", path, "--no-such-option", "duration:0s"}, "unknown option"},
		"with bad condition":    {[]string{"--pidfile", path, "nonsense"}, "invalid release condition"},
		"describe with pidfile": {[]string{"--describe", "--pidfile", path}, "--describe"},
		"version with pidfile":  {[]string{"--version", "--pidfile", path}, "--version"},
	} {
		t.Run(name, func(t *testing.T) {
			input := &trackingReader{}
			var output, diagnostics bytes.Buffer
			if status := run(tc.args, input, &output, &diagnostics); status != 2 {
				t.Fatalf("status = %d, want 2; diagnostics = %q", status, diagnostics.String())
			}
			if output.Len() != 0 {
				t.Fatalf("stdout = %q, want empty", output.String())
			}
			if input.reads != 0 {
				t.Fatalf("stdin was read %d times", input.reads)
			}
			if !strings.Contains(diagnostics.String(), tc.want) {
				t.Fatalf("diagnostics = %q, want %q", diagnostics.String(), tc.want)
			}
			if _, err := os.Lstat(path); err == nil {
				t.Fatal("a pre-start error created the PID file")
			}
		})
	}
}

func TestPidfileIsNotCreatedByMetaInformationOptions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dam.pid")
	for _, args := range [][]string{
		{"--help", "--pidfile", path},
		{"--pidfile", path, "-h"},
		{"--help", "--pidfile", path, "--pidfile", path},
		{"--pidfile=", "--help"},
	} {
		input := &trackingReader{}
		var output, diagnostics bytes.Buffer
		if status := run(args, input, &output, &diagnostics); status != 0 {
			t.Fatalf("run(%q) status = %d, diagnostics = %q", args, status, diagnostics.String())
		}
		if output.String() != helpText {
			t.Fatalf("run(%q) did not print help: %q", args, output.String())
		}
		if _, err := os.Lstat(path); err == nil {
			t.Fatalf("run(%q) created the PID file", args)
		}
	}
}

func TestDocumentationDescribesPidfileAndCapabilities(t *testing.T) {
	// Line wraps and code-span backticks are not part of the wording.
	readme := strings.Join(strings.Fields(strings.ReplaceAll(readRepositoryDocumentation(t, "README.md"), "`", "")), " ")
	for _, want := range []string{
		"## --pidfile",
		"--pidfile PATH",
		"--pidfile=PATH",
		"writable only by the user",
		"RuntimeDirectory=",
		"$XDG_RUNTIME_DIR",
		"SIGKILL",
		"reused",
		"signal:USR1",
		"capabilities",
		`{"pidfile":true,"events_fd":{"profile":"best-effort"}}`,
		"SIGTERM, SIGINT, and SIGHUP",
	} {
		if !strings.Contains(readme, want) {
			t.Errorf("README.md is missing --pidfile documentation %q", want)
		}
	}
	if strings.Contains(readme, "does not claim an event-FD interface") {
		t.Error("README.md still says --describe does not describe the event-FD interface (SPEC §8, D-2)")
	}

	migrationStart := strings.Index(readme, "## Migrating to v0.6.0")
	if migrationStart < 0 {
		t.Fatal("README.md is missing the v0.6.0 migration section")
	}
	migration := readme[migrationStart:]
	if next := strings.Index(migration[len("## Migrating to v0.6.0"):], " ## "); next >= 0 {
		migration = migration[:len("## Migrating to v0.6.0")+next]
	}
	for _, want := range []string{"--pidfile", "capabilities", "cli_schema"} {
		if !strings.Contains(migration, want) {
			t.Errorf("v0.6.0 migration notes do not mention %q", want)
		}
	}
}
