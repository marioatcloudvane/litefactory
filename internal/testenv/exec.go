package testenv

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// outputCap bounds the command output runCommand keeps: the last 64 KiB.
const outputCap = 64 << 10

// runCommand runs command with sh -c in dir, with the process environment
// plus env, and returns the tail of its combined output. The command runs in
// its own process group; on timeout or cancel the whole group is killed.
func runCommand(ctx context.Context, dir, command string, env []string, timeout time.Duration) ([]byte, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	//nolint:gosec // G204: seed and health commands come from the repository's reviewed state file; running them is this service's job.
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out := &tailBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if err != nil && ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("timed out after %s: %w", timeout, err)
		} else {
			err = fmt.Errorf("canceled: %w", err)
		}
	}
	return out.Bytes(), err
}

// stateEnv returns the LF_TESTENV_* variables naming state st at hash.
func stateEnv(st State, hash string) []string {
	return []string{
		"LF_TESTENV_STATE=" + st.Name,
		"LF_TESTENV_HASH=" + hash,
	}
}

// tailBuffer keeps the last outputCap bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if n >= outputCap {
		b.buf = append(b.buf[:0], p[n-outputCap:]...)
		return n, nil
	}
	b.buf = append(b.buf, p...)
	if over := len(b.buf) - outputCap; over > 0 {
		b.buf = append(b.buf[:0], b.buf[over:]...)
	}
	return n, nil
}

// Bytes returns a copy of the kept output.
func (b *tailBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf...)
}
