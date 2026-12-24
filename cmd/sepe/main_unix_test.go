//go:build unix

package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/AbrahamCete/sepe-cli/internal/sepe"
)

const (
	unixParoBanner = ";;;;PARO REGISTRADO POR MUNICIPIOS DESGLOSADO POR SEXO, TRAMOS DE EDAD Y SECTOR DE LA ACTIVIDAD ECON\xd3MICA;;;;;;;;;;;;;;;"
	unixParoHeader = "C\xf3digo mes ;mes;C\xf3digo de CA;Comunidad Aut\xf3noma;Codigo Provincia;Provincia;Codigo Municipio; Municipio;total Paro Registrado;Paro hombre edad < 25;Paro hombre edad 25 -45 ;Paro hombre edad >=45;Paro mujer edad < 25;Paro mujer edad 25 -45 ;Paro mujer edad >=45;Paro Agricultura;Paro Industria;Paro Construcci\xf3n;Paro Servicios;Paro Sin empleo Anterior"
)

// buildLargeLatin1ParoCSV produces a valid Latin-1 CSV large enough that the child's
// JSON output exceeds a Linux pipe buffer, making the first stdout write stall.
func buildLargeLatin1ParoCSV(rows int) []byte {
	var sb strings.Builder
	sb.WriteString(unixParoBanner + "\r\n" + unixParoHeader + "\r\n")
	longName := strings.Repeat("Abl\xedta ", 8)
	for i := 1; i <= rows; i++ {
		sb.WriteString(fmt.Sprintf("202601;Enero de 2026;1;Andaluc\xeda;4;Almer\xeda;%05d;%s-%05d;65;0;10;24;0;10;21;10;<5;5;45;<5\r\n", i, longName, i))
	}
	return []byte(sb.String())
}

func prefillPipe(t *testing.T, pw *os.File) {
	t.Helper()
	fd := int(pw.Fd())
	if err := syscall.SetNonblock(fd, true); err != nil {
		t.Fatalf("SetNonblock: %v", err)
	}
	chunk := bytes.Repeat([]byte("Y"), 4096)
	for {
		if _, werr := syscall.Write(fd, chunk); werr != nil {
			break
		}
	}
	if err := syscall.SetNonblock(fd, false); err != nil {
		t.Fatalf("SetNonblock(false): %v", err)
	}
}

func TestMainSIGPIPEExitsOneAndPrefilledPipesArePreserved(t *testing.T) {
	bin := buildTestBinary(t)

	t.Run("closed stdout pipe exits 1 instead of dying by SIGPIPE", func(t *testing.T) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatalf("os.Pipe: %v", err)
		}
		_ = r.Close()
		defer w.Close()

		cmd := exec.Command(bin, "version")
		cmd.Stdout = w
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err = cmd.Run()
		var exitErr *exec.ExitError
		if !errorAsExit(err, &exitErr) {
			t.Fatalf("expected ExitError on closed stdout pipe, got %v", err)
		}
		ws := exitErr.Sys().(syscall.WaitStatus)
		if ws.Signaled() {
			t.Fatalf("process died by signal %v instead of exiting 1 via EPIPE", ws.Signal())
		}
		if exitErr.ExitCode() != 1 {
			t.Fatalf("expected exit code 1, got %d (stderr=%s)", exitErr.ExitCode(), stderr.String())
		}
		if !strings.Contains(stderr.String(), `"error"`) {
			t.Fatalf("expected JSON error envelope on stderr, got %q", stderr.String())
		}
	})

	t.Run("pre-filled stdout and stderr pipes preserve prior bytes and full child output", func(t *testing.T) {
		outR, outW, err := os.Pipe()
		if err != nil {
			t.Fatalf("os.Pipe stdout: %v", err)
		}
		defer outR.Close()
		errR, errW, err := os.Pipe()
		if err != nil {
			t.Fatalf("os.Pipe stderr: %v", err)
		}
		defer errR.Close()

		const outPrefix = "PREEXISTING-STDOUT\n"
		const errPrefix = "PREEXISTING-STDERR\n"
		if _, err := outW.WriteString(outPrefix); err != nil {
			t.Fatalf("prefill stdout: %v", err)
		}
		if _, err := errW.WriteString(errPrefix); err != nil {
			t.Fatalf("prefill stderr: %v", err)
		}

		cmd := exec.Command(bin, "paro", "--year", "1999")
		cmd.Stdout = outW
		cmd.Stderr = errW
		if err := cmd.Start(); err != nil {
			t.Fatalf("cmd.Start: %v", err)
		}
		_ = outW.Close()
		_ = errW.Close()

		var outBuf, errBuf bytes.Buffer
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _, _ = io.Copy(&outBuf, outR) }()
		go func() { defer wg.Done(); _, _ = io.Copy(&errBuf, errR) }()
		err = cmd.Wait()
		wg.Wait()

		var exitErr *exec.ExitError
		if !errorAsExit(err, &exitErr) || exitErr.ExitCode() != 2 {
			t.Fatalf("expected exit 2, got err=%v", err)
		}
		if outBuf.String() != outPrefix {
			t.Fatalf("stdout = %q, want only the preserved prefix", outBuf.String())
		}
		if !strings.HasPrefix(errBuf.String(), errPrefix) {
			t.Fatalf("stderr lost its preserved prefix: %q", errBuf.String())
		}
		if !strings.Contains(errBuf.String(), `"validation_error"`) {
			t.Fatalf("stderr missing child JSON error envelope: %q", errBuf.String())
		}
	})

	t.Run("pre-filled stdout pipe preserves prefix before version JSON", func(t *testing.T) {
		outR, outW, err := os.Pipe()
		if err != nil {
			t.Fatalf("os.Pipe: %v", err)
		}
		defer outR.Close()
		const prefix = "ALREADY-BUFFERED\n"
		if _, err := outW.WriteString(prefix); err != nil {
			t.Fatalf("prefill: %v", err)
		}
		cmd := exec.Command(bin, "version")
		cmd.Stdout = outW
		if err := cmd.Start(); err != nil {
			t.Fatalf("cmd.Start: %v", err)
		}
		_ = outW.Close()
		var outBuf bytes.Buffer
		_, _ = io.Copy(&outBuf, outR)
		if err := cmd.Wait(); err != nil {
			t.Fatalf("version failed: %v", err)
		}
		got := outBuf.String()
		if !strings.HasPrefix(got, prefix) || !strings.Contains(got, `"version"`) {
			t.Fatalf("stdout = %q", got)
		}
	})
}

func TestMainSIGTERMTerminatesStalledPipesAndSlowFetch(t *testing.T) {
	bin := buildTestBinary(t)

	t.Run("SIGTERM terminates CLI promptly when stdout pipe is full and unread", func(t *testing.T) {
		payload := buildLargeLatin1ParoCSV(400)
		served := make(chan struct{})
		var servedOnce sync.Once
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == sepe.DatasetPathPrefix+"Paro_por_municipios_2026_csv.csv" {
				_, _ = w.Write(payload)
				servedOnce.Do(func() { close(served) })
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		pr, pw, err := os.Pipe()
		if err != nil {
			t.Fatalf("os.Pipe: %v", err)
		}
		defer pr.Close()
		prefillPipe(t, pw)

		cmd := exec.Command(bin, "paro", "--year", "2026")
		cmd.Env = append(os.Environ(), "SEPE_BASE_URL="+srv.URL)
		cmd.Stdout = pw
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			_ = pw.Close()
			t.Fatalf("cmd.Start: %v", err)
		}
		_ = pw.Close()

		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()

		select {
		case <-served:
		case earlyErr := <-done:
			t.Fatalf("process exited before fetching CSV: err=%v stderr=%s", earlyErr, stderr.String())
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatal("child never fetched CSV payload from loopback server")
		}
		time.Sleep(150 * time.Millisecond)

		select {
		case earlyErr := <-done:
			t.Fatalf("process exited before SIGTERM (stdout pipe was not stalled): err=%v stderr=%s", earlyErr, stderr.String())
		default:
		}

		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("signal SIGTERM: %v", err)
		}

		select {
		case waitErr := <-done:
			var exitErr *exec.ExitError
			if !errorAsExit(waitErr, &exitErr) {
				t.Fatalf("expected non-zero ExitError after SIGTERM on stalled stdout, got %v", waitErr)
			}
			if exitErr.Sys().(syscall.WaitStatus).Signaled() {
				t.Fatalf("process died by signal instead of controlled exit")
			}
		case <-time.After(2 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatal("CLI process hung on SIGTERM while stdout pipe was full and unread")
		}
	})

	t.Run("SIGTERM terminates CLI promptly when stderr pipe is full and unread", func(t *testing.T) {
		pr, pw, err := os.Pipe()
		if err != nil {
			t.Fatalf("os.Pipe: %v", err)
		}
		defer pr.Close()
		prefillPipe(t, pw)

		cmd := exec.Command(bin, "unknowncmd")
		cmd.Stderr = pw
		if err := cmd.Start(); err != nil {
			_ = pw.Close()
			t.Fatalf("cmd.Start: %v", err)
		}
		_ = pw.Close()

		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()

		time.Sleep(150 * time.Millisecond)
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("signal SIGTERM: %v", err)
		}

		select {
		case waitErr := <-done:
			var exitErr *exec.ExitError
			if !errorAsExit(waitErr, &exitErr) {
				t.Fatalf("expected non-zero ExitError after SIGTERM on stalled stderr, got %v", waitErr)
			}
		case <-time.After(2 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatal("CLI process hung on SIGTERM while stderr pipe was full and unread")
		}
	})

	t.Run("SIGTERM cancels an in-flight upstream fetch", func(t *testing.T) {
		started := make(chan struct{})
		release := make(chan struct{})
		var startedOnce sync.Once
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			startedOnce.Do(func() { close(started) })
			<-release
			_, _ = w.Write([]byte("late"))
		}))
		defer srv.Close()
		defer close(release)

		cmd := exec.Command(bin, "paro", "--year", "2026")
		cmd.Env = append(os.Environ(), "SEPE_BASE_URL="+srv.URL)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatalf("cmd.Start: %v", err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()

		select {
		case <-started:
		case earlyErr := <-done:
			t.Fatalf("process exited before reaching server: err=%v stderr=%s", earlyErr, stderr.String())
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatal("child never reached loopback server")
		}
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("signal SIGTERM: %v", err)
		}
		select {
		case waitErr := <-done:
			var exitErr *exec.ExitError
			if !errorAsExit(waitErr, &exitErr) || exitErr.ExitCode() != 1 {
				t.Fatalf("expected exit 1 after SIGTERM during fetch, got %v stderr=%s", waitErr, stderr.String())
			}
		case <-time.After(2 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatal("CLI process hung on SIGTERM during slow fetch")
		}
	})
}
