// Command kunshi syncs every gentle-ai agent profile with stock
// gentle-ai and applies per-profile post-rules. All logic lives in internal/cli.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	_ "github.com/diegoazh/kunshi/internal/agents/all"
	"github.com/diegoazh/kunshi/internal/cli"
	"github.com/diegoazh/kunshi/internal/safetext"
)

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	rt, err := cli.DefaultRuntime()
	if err != nil {
		fmt.Fprintln(os.Stderr, safetext.Clean(err.Error()))
		return cli.ExitError
	}
	ctx, stop := signal.NotifyContext(context.Background(), shutdownSignals()...)
	defer stop()
	return cli.Run(ctx, args, rt, os.Stdout, os.Stderr)
}
