package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func buildTestBinary(t *testing.T) string {
	t.Helper()
	name := "sepe"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	out := filepath.Join(t.TempDir(), name)
	cmd := exec.Command("go", "build", "-o", out, ".")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(b))
	}
	return out
}

func errorAsExit(err error, target **exec.ExitError) bool {
	return errors.As(err, target)
}

func TestResolveVersion(t *testing.T) {
	original := version
	defer func() { version = original }()

	version = "9.9.9"
	if got := resolveVersion(); got != "9.9.9" {
		t.Fatalf("resolveVersion with ldflags = %q, want 9.9.9", got)
	}
	version = "  "
	if got := resolveVersion(); got == "" {
		t.Fatalf("resolveVersion fallback must never be empty")
	}
	version = " 1.2.3 "
	if got := resolveVersion(); got != "1.2.3" {
		t.Fatalf("resolveVersion trims spaces: %q", got)
	}
}

func TestMainBinaryCLIAndEnvValidation(t *testing.T) {
	bin := buildTestBinary(t)

	t.Run("version outputs valid JSON", func(t *testing.T) {
		cmd := exec.Command(bin, "version")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("version failed: %v", err)
		}
		if !strings.Contains(string(out), `"sepe"`) || !strings.Contains(string(out), `"version"`) {
			t.Fatalf("unexpected version output: %s", string(out))
		}
	})

	t.Run("catalog works offline with mixed-case LOCALHOST override", func(t *testing.T) {
		cmd := exec.Command(bin, "catalog")
		cmd.Env = append(os.Environ(), "SEPE_BASE_URL=http://LOCALHOST:1")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("catalog with LOCALHOST override failed: %v", err)
		}
		if !strings.Contains(string(out), "CC-BY 4.0") || !strings.Contains(string(out), "paro_por_municipios") {
			t.Fatalf("catalog output = %s", string(out))
		}
	})

	t.Run("explicit blank SEPE_BASE_URL fails closed exit 2", func(t *testing.T) {
		cmd := exec.Command(bin, "catalog")
		cmd.Env = append(os.Environ(), "SEPE_BASE_URL=   ")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		var exitErr *exec.ExitError
		if !errorAsExit(err, &exitErr) || exitErr.ExitCode() != 2 {
			t.Fatalf("expected exit 2 on blank SEPE_BASE_URL, got err=%v stderr=%s", err, stderr.String())
		}
		if !strings.Contains(stderr.String(), `"validation_error"`) {
			t.Fatalf("expected JSON validation_error envelope, got %s", stderr.String())
		}
	})

	t.Run("non-loopback SEPE_BASE_URL fails closed exit 2 with human error", func(t *testing.T) {
		cmd := exec.Command(bin, "catalog", "--human")
		cmd.Env = append(os.Environ(), "SEPE_BASE_URL=https://evil.example.com")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		var exitErr *exec.ExitError
		if !errorAsExit(err, &exitErr) || exitErr.ExitCode() != 2 {
			t.Fatalf("expected exit 2 on non-loopback SEPE_BASE_URL, got err=%v stderr=%s", err, stderr.String())
		}
		if !strings.Contains(stderr.String(), "Error [validation_error]") {
			t.Fatalf("expected human error text, got %s", stderr.String())
		}
	})

	t.Run("seed-based loopback override is rejected", func(t *testing.T) {
		cmd := exec.Command(bin, "catalog")
		cmd.Env = append(os.Environ(), "SEPE_BASE_URL=http://127.0.0.2:8080")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		var exitErr *exec.ExitError
		if !errorAsExit(err, &exitErr) || exitErr.ExitCode() != 2 {
			t.Fatalf("expected exit 2 on non-allowlisted loopback IP, got err=%v stderr=%s", err, stderr.String())
		}
		if !strings.Contains(stderr.String(), "loopback hosts") {
			t.Fatalf("stderr = %s", stderr.String())
		}
	})
}
