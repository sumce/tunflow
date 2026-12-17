package storage

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	datadirLockTestHelperEnv = "TUNFLOW_STORAGE_DATADIR_LOCK_HELPER"
	datadirLockTestDirEnv    = "TUNFLOW_STORAGE_DATADIR_LOCK_DIR"
)

// TestDataDirLockHelperProcess is a re-exec helper, not a regular test. The
// cross-process tests below start the test binary again with
// -test.run=^TestDataDirLockHelperProcess$ and these environment variables.
// The helper acquires the lock, announces READY, and holds it until the parent
// closes stdin; a crash is simulated by killing the helper process.
func TestDataDirLockHelperProcess(t *testing.T) {
	if os.Getenv(datadirLockTestHelperEnv) == "" {
		t.Skip("helper process for cross-process data directory lock tests")
	}
	dir := os.Getenv(datadirLockTestDirEnv)
	if dir == "" {
		fmt.Fprintln(os.Stderr, "data directory lock helper: missing data directory")
		os.Exit(2)
	}
	lock, err := AcquireDataDirLock(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "data directory lock helper: acquire: %v\n", err)
		os.Exit(3)
	}
	fmt.Fprintln(os.Stdout, "READY")
	_, _ = io.Copy(io.Discard, os.Stdin)
	if err := lock.Release(); err != nil {
		fmt.Fprintf(os.Stderr, "data directory lock helper: release: %v\n", err)
		os.Exit(4)
	}
	fmt.Fprintln(os.Stdout, "RELEASED")
}

// datadirLockTestBuffer is a goroutine-safe bytes.Buffer for capturing the
// helper's output while the process is still running.
type datadirLockTestBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *datadirLockTestBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *datadirLockTestBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type datadirLockTestProc struct {
	t       *testing.T
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  *datadirLockTestBuffer
	stderr  *datadirLockTestBuffer
	waited  bool
	waitErr error
}

func startDataDirLockTestProc(t *testing.T, dir string) *datadirLockTestProc {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("resolve test binary: %v", err)
	}
	cmd := exec.Command(exe, "-test.run=^TestDataDirLockHelperProcess$")
	cmd.Env = append(os.Environ(),
		datadirLockTestHelperEnv+"=1",
		datadirLockTestDirEnv+"="+dir,
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("create helper stdin pipe: %v", err)
	}
	stdout := &datadirLockTestBuffer{}
	stderr := &datadirLockTestBuffer{}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper process: %v", err)
	}
	p := &datadirLockTestProc{t: t, cmd: cmd, stdin: stdin, stdout: stdout, stderr: stderr}
	t.Cleanup(p.kill)
	return p
}

func (p *datadirLockTestProc) waitForOutput(want string) {
	p.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if strings.Contains(p.stdout.String(), want) {
			return
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("timed out waiting for helper output %q; stdout: %q; stderr: %q",
				want, p.stdout.String(), p.stderr.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (p *datadirLockTestProc) closeStdin() {
	p.t.Helper()
	if p.stdin == nil {
		return
	}
	if err := p.stdin.Close(); err != nil {
		p.t.Fatalf("close helper stdin: %v", err)
	}
	p.stdin = nil
}

func (p *datadirLockTestProc) wait() error {
	if p.waited {
		return p.waitErr
	}
	p.waited = true
	p.waitErr = p.cmd.Wait()
	return p.waitErr
}

func (p *datadirLockTestProc) kill() {
	if p.cmd.Process != nil && !p.waited {
		_ = p.cmd.Process.Kill()
	}
	_ = p.wait()
}

func acquireDataDirLockEventually(t *testing.T, dir string, timeout time.Duration) *DataDirLock {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		lock, err := AcquireDataDirLock(dir)
		if err == nil {
			return lock
		}
		if !errors.Is(err, ErrDataDirLocked) || time.Now().After(deadline) {
			t.Fatalf("AcquireDataDirLock(%q) = %v, want success", dir, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAcquireDataDirLockIsExclusiveAndReusable(t *testing.T) {
	dir := t.TempDir()
	lock, err := AcquireDataDirLock(dir)
	if err != nil {
		t.Fatalf("AcquireDataDirLock(%q) = %v, want success", dir, err)
	}
	if lock == nil {
		t.Fatal("AcquireDataDirLock returned a nil lock without an error")
	}

	lockPath := filepath.Join(dir, dataDirLockFileName)
	info, err := os.Stat(lockPath)
	if err != nil {
		t.Fatalf("stat lock file: %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Errorf("lock file mode = %v, want a regular file", info.Mode())
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != dataDirLockFileMode {
		t.Errorf("lock file permissions = %04o, want %04o", info.Mode().Perm(), dataDirLockFileMode)
	}

	second, err := AcquireDataDirLock(dir)
	if err == nil {
		_ = second.Release()
		t.Fatal("second AcquireDataDirLock succeeded while the directory was locked")
	}
	if !errors.Is(err, ErrDataDirLocked) {
		t.Errorf("second AcquireDataDirLock error = %v, want ErrDataDirLocked", err)
	}
	if !strings.Contains(err.Error(), "lock data directory") {
		t.Errorf("second AcquireDataDirLock error = %q, want it to describe the locked directory", err)
	}
	if second != nil {
		t.Errorf("failed AcquireDataDirLock returned a non-nil lock")
	}

	if err := lock.Release(); err != nil {
		t.Fatalf("Release() = %v, want nil", err)
	}
	if err := lock.Release(); err != nil {
		t.Errorf("second Release() = %v, want nil", err)
	}
	var nilLock *DataDirLock
	if err := nilLock.Release(); err != nil {
		t.Errorf("nil Release() = %v, want nil", err)
	}
	if _, err := os.Stat(lockPath); err != nil {
		t.Errorf("lock file was removed by Release: %v", err)
	}

	again, err := AcquireDataDirLock(dir)
	if err != nil {
		t.Fatalf("AcquireDataDirLock after Release = %v, want success", err)
	}
	if err := again.Release(); err != nil {
		t.Fatalf("Release() after reacquire = %v, want nil", err)
	}
}

func TestAcquireDataDirLockAllowsDifferentDirectories(t *testing.T) {
	parent := t.TempDir()
	dirA := filepath.Join(parent, "a", "data")
	dirB := filepath.Join(parent, "b", "data")

	lockA, err := AcquireDataDirLock(dirA)
	if err != nil {
		t.Fatalf("AcquireDataDirLock(%q) = %v, want success", dirA, err)
	}
	lockB, err := AcquireDataDirLock(dirB)
	if err != nil {
		_ = lockA.Release()
		t.Fatalf("AcquireDataDirLock(%q) = %v, want success while %q is locked", dirB, err, dirA)
	}
	if runtime.GOOS != "windows" {
		for _, dir := range []string{dirA, dirB} {
			info, err := os.Stat(dir)
			if err != nil {
				t.Fatalf("stat data directory %q: %v", dir, err)
			}
			if !info.IsDir() {
				t.Errorf("%q is not a directory", dir)
			}
			if info.Mode().Perm() != dataDirLockDirMode {
				t.Errorf("data directory %q permissions = %04o, want %04o", dir, info.Mode().Perm(), dataDirLockDirMode)
			}
		}
	}
	if err := lockB.Release(); err != nil {
		t.Errorf("Release() for %q = %v", dirB, err)
	}
	if err := lockA.Release(); err != nil {
		t.Errorf("Release() for %q = %v", dirA, err)
	}
}

func TestAcquireDataDirLockIgnoresStaleLockFile(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, dataDirLockFileName)
	const stale = "stale lock file left by a crashed process\n"
	if err := os.WriteFile(lockPath, []byte(stale), 0o600); err != nil {
		t.Fatalf("write stale lock file: %v", err)
	}

	lock, err := AcquireDataDirLock(dir)
	if err != nil {
		t.Fatalf("AcquireDataDirLock with a stale lock file = %v, want success", err)
	}
	if err := lock.Release(); err != nil {
		t.Fatalf("Release() = %v, want nil", err)
	}
	// Windows byte-range locks are mandatory, so read only after Release.
	data, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatalf("read lock file: %v", err)
	}
	if string(data) != stale {
		t.Errorf("lock file contents = %q, want them untouched (%q)", data, stale)
	}
}

func TestAcquireDataDirLockRejectsInvalidPaths(t *testing.T) {
	tests := []struct {
		name    string
		dataDir func(t *testing.T) string
	}{
		{
			name:    "empty",
			dataDir: func(t *testing.T) string { return "" },
		},
		{
			name:    "whitespace only",
			dataDir: func(t *testing.T) string { return " \t\n" },
		},
		{
			name:    "NUL byte",
			dataDir: func(t *testing.T) string { return t.TempDir() + "\x00" },
		},
		{
			name: "path is a regular file",
			dataDir: func(t *testing.T) string {
				path := filepath.Join(t.TempDir(), "data-file")
				if err := os.WriteFile(path, []byte("not a directory"), 0o600); err != nil {
					t.Fatalf("write data file: %v", err)
				}
				return path
			},
		},
		{
			name: "lock path is a directory",
			dataDir: func(t *testing.T) string {
				dir := t.TempDir()
				if err := os.Mkdir(filepath.Join(dir, dataDirLockFileName), 0o700); err != nil {
					t.Fatalf("create lock directory: %v", err)
				}
				return dir
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := tc.dataDir(t)
			lock, err := AcquireDataDirLock(dir)
			if err == nil {
				_ = lock.Release()
				t.Fatalf("AcquireDataDirLock(%q) succeeded, want an error", dir)
			}
			if errors.Is(err, ErrDataDirLocked) {
				t.Errorf("AcquireDataDirLock(%q) error = %v, want a path error rather than ErrDataDirLocked", dir, err)
			}
			if lock != nil {
				t.Errorf("failed AcquireDataDirLock(%q) returned a non-nil lock", dir)
			}
		})
	}
}

func TestDataDirLockCrossProcessContentionAndCrashRelease(t *testing.T) {
	dir := t.TempDir()
	proc := startDataDirLockTestProc(t, dir)
	proc.waitForOutput("READY")

	lock, err := AcquireDataDirLock(dir)
	if err == nil {
		_ = lock.Release()
		t.Fatal("AcquireDataDirLock succeeded while a separate process held the lock")
	}
	if !errors.Is(err, ErrDataDirLocked) {
		t.Fatalf("AcquireDataDirLock while another process holds the lock = %v, want ErrDataDirLocked", err)
	}

	if err := proc.cmd.Process.Kill(); err != nil {
		t.Fatalf("kill helper process: %v", err)
	}
	_ = proc.wait()
	// The kill is not a clean shutdown: the OS must release the lock when the
	// process dies so a new instance can take the data directory over.
	lock = acquireDataDirLockEventually(t, dir, 5*time.Second)
	if err := lock.Release(); err != nil {
		t.Fatalf("Release() after crash takeover = %v, want nil", err)
	}
}

func TestDataDirLockCrossProcessRelease(t *testing.T) {
	dir := t.TempDir()
	proc := startDataDirLockTestProc(t, dir)
	proc.waitForOutput("READY")

	lock, err := AcquireDataDirLock(dir)
	if err == nil {
		_ = lock.Release()
		t.Fatal("AcquireDataDirLock succeeded while a separate process held the lock")
	}
	if !errors.Is(err, ErrDataDirLocked) {
		t.Fatalf("AcquireDataDirLock while another process holds the lock = %v, want ErrDataDirLocked", err)
	}

	proc.closeStdin()
	proc.waitForOutput("RELEASED")
	if err := proc.wait(); err != nil {
		t.Fatalf("helper process exited with %v; stderr: %s", err, proc.stderr.String())
	}

	acquired := acquireDataDirLockEventually(t, dir, 5*time.Second)
	if err := acquired.Release(); err != nil {
		t.Fatalf("Release() after cross-process release = %v, want nil", err)
	}
}
