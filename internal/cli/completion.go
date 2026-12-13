package cli

import (
	"embed"
	"fmt"
	"strings"
)

//go:embed completions/*
var completionFS embed.FS

var completionFiles = map[string]string{
	"bash": "completions/winnow.bash",
	"zsh":  "completions/winnow.zsh",
	"fish": "completions/winnow.fish",
}

// cmdCompletion prints a shell completion script to standard output.
func (a *App) cmdCompletion(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(a.Err, "usage: winnow completion bash|zsh|fish")
		fmt.Fprintln(a.Err, "  bash: winnow completion bash | sudo tee /etc/bash_completion.d/winnow")
		fmt.Fprintln(a.Err, "  zsh:  winnow completion zsh > \"${fpath[1]}/_winnow\"")
		fmt.Fprintln(a.Err, "  fish: winnow completion fish > ~/.config/fish/completions/winnow.fish")
		return ExitUsage
	}
	name, ok := completionFiles[strings.ToLower(args[0])]
	if !ok {
		fmt.Fprintf(a.Err, "winnow: no completion for %q (use bash, zsh or fish)\n", args[0])
		return ExitUsage
	}
	b, err := completionFS.ReadFile(name)
	if err != nil {
		fmt.Fprintln(a.Err, "winnow:", err)
		return ExitFailure
	}
	a.Out.Write(b)
	return ExitOK
}
