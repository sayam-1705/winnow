package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"syscall"
	"unsafe"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/gui"
	"github.com/sayam-1705/winnow/internal/priv"
	"github.com/sayam-1705/winnow/internal/scanners"
)

// Main runs the real program. It is separate from App so tests can drive App
// with fakes.
func Main(ctx context.Context, args []string, stdout, stderr io.Writer, stdin io.Reader, version string) int {
	if len(args) > 0 && args[0] == "helper" {
		return runHelper(ctx, args[1:], stderr)
	}
	logPath, configPath := "", ""
	if home, err := os.UserHomeDir(); err == nil {
		logPath = core.DefaultLogPath(home)
		configPath = core.ConfigPath(home)
	}
	app := &App{
		Out:        stdout,
		Err:        stderr,
		In:         stdin,
		Version:    version,
		LogPath:    logPath,
		NewEngine:  realEngine,
		ConfigPath: configPath,
		IsTTY:      stdinIsTTY,
		ServeGUI: func(ctx context.Context, eng *core.Engine, addr string, open bool, out io.Writer) error {
			return gui.Serve(ctx, gui.Options{Engine: eng, Version: version, LogPath: logPath}, addr, open, out)
		},
	}
	return app.Run(ctx, args)
}

func realEngine(cfg core.Config) (*core.Engine, error) {
	env, err := core.NewEnv()
	if err != nil {
		return nil, err
	}
	env.Cfg = cfg
	guard := core.NewGuard(env.Root, env.Home, cfg.ScanRoots...)
	ignore, err := core.LoadIgnore(core.IgnorePath(env.Home))
	if err != nil {
		return nil, fmt.Errorf("reading the ignore list: %w", err)
	}
	return &core.Engine{
		Ignore:   ignore,
		Env:      env,
		Guard:    guard,
		Scanners: scanners.All(),
		Priv:     priv.NewClient(env, guard),
		Log:      core.NewActionLog(core.DefaultLogPath(env.Home)),
	}, nil
}

func stdinIsTTY() bool { return isTerminal(os.Stdin) }

// isTerminal reports whether f is an interactive terminal. Checking for a
// character device is not enough: /dev/null is one too. TCGETS only succeeds
// on a real terminal.
func isTerminal(f *os.File) bool {
	var t syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TCGETS, uintptr(unsafe.Pointer(&t)))
	return errno == 0
}

// runHelper is `winnow helper <op> <args...>`, started through pkexec. It
// re-validates the operation, so it is safe even if called by hand.
func runHelper(ctx context.Context, args []string, stderr io.Writer) int {
	if len(args) < 1 {
		fmt.Fprintln(stderr, "usage: winnow helper <operation> [args...] (internal; started automatically)")
		return ExitUsage
	}
	env, err := core.NewEnv()
	if err != nil {
		fmt.Fprintln(stderr, "winnow helper:", err)
		return ExitFailure
	}
	guard := core.NewGuard(env.Root, env.Home)
	v := &priv.Validator{Env: env, Guard: guard}
	if err := priv.RunHelper(ctx, v, args[0], args[1:]); err != nil {
		fmt.Fprintln(stderr, "winnow helper:", err)
		return ExitFailure
	}
	return ExitOK
}
