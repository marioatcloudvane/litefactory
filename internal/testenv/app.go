package testenv

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// runningApp is the app process started for one copy.
type runningApp struct {
	cmd  *exec.Cmd
	done chan struct{} // closed when the process has exited
	out  *tailBuffer
	once sync.Once
}

// startApp starts st's app for the copy d describes, sets d.AppURL and waits
// until the app answers HTTP. The process outlives ctx; stop ends it.
func (s *Service) startApp(ctx context.Context, st State, hash string, d *Descriptor) (*runningApp, error) {
	port, err := freePort(ctx)
	if err != nil {
		return nil, fmt.Errorf("testenv: app port: %w", err)
	}
	d.AppURL = "http://127.0.0.1:" + strconv.Itoa(port)

	// The app outlives the request, so its process ignores ctx's cancellation.
	//nolint:gosec // G204: the app command comes from the repository's reviewed state file; running it is this service's job.
	cmd := exec.CommandContext(context.WithoutCancel(ctx), "sh", "-c", st.App.Start)
	cmd.Dir = s.opts.RepoDir
	cmd.Env = append(append(append(os.Environ(), d.Env()...), "PORT="+strconv.Itoa(port)), stateEnv(st, hash)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// Do not let a grandchild that keeps the output pipe open hold Wait.
	cmd.WaitDelay = time.Second
	a := &runningApp{cmd: cmd, done: make(chan struct{}), out: &tailBuffer{}}
	cmd.Stdout = a.out
	cmd.Stderr = a.out
	if err := cmd.Start(); err != nil {
		d.AppURL = ""
		return nil, fmt.Errorf("testenv: start app for state %q: %w", st.Name, err)
	}
	go func() {
		_ = cmd.Wait()
		close(a.done)
	}()

	readyPath := st.App.ReadyPath
	if readyPath == "" {
		readyPath = "/"
	}
	wait := min(s.opts.CommandTimeout, 60*time.Second)
	if err := waitReady(ctx, d.AppURL+readyPath, wait, a.done); err != nil {
		a.stop()
		d.AppURL = ""
		return nil, fmt.Errorf("testenv: app for state %q not ready: %w\n%s",
			st.Name, err, outputTail(redact(string(a.out.Bytes()), st.Tokens), reportTailLines))
	}
	return a, nil
}

// waitReady polls url every 100ms until it returns any HTTP response, the
// process exits, wait passes or ctx ends.
func waitReady(ctx context.Context, url string, wait time.Duration, done <-chan struct{}) error {
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		if resp, err := client.Do(req); err == nil {
			_ = resp.Body.Close()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
			return errors.New("app exited before it was ready")
		case <-deadline.C:
			return fmt.Errorf("no HTTP response from %s within %s", url, wait)
		case <-tick.C:
		}
	}
}

// freePort returns a TCP port on 127.0.0.1 that was free a moment ago.
func freePort(ctx context.Context) (int, error) {
	var lc net.ListenConfig
	l, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok {
		return 0, errors.Join(fmt.Errorf("unexpected listener address %s", l.Addr()), l.Close())
	}
	return addr.Port, l.Close()
}

// stop ends the app's process group: SIGTERM, then SIGKILL after 5s. A
// final SIGKILL reaches any group member left after the shell exited.
// It is safe to call more than once.
func (a *runningApp) stop() {
	a.once.Do(func() {
		pgid := a.cmd.Process.Pid
		_ = syscall.Kill(-pgid, syscall.SIGTERM)
		select {
		case <-a.done:
		case <-time.After(5 * time.Second):
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			<-a.done
		}
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	})
}
