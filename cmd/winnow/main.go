// Command winnow is a safe, explainable cleanup tool for Ubuntu.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/sayam-1705/winnow/internal/cli"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Main(ctx, os.Args[1:], os.Stdout, os.Stderr, os.Stdin, version)
	stop()
	os.Exit(code)
}
