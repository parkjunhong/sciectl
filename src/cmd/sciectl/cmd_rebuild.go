package main

import (
	"context"
	"os"

	"github.com/parkjunhong/sciectl/src/internal/rebuild"
	"github.com/parkjunhong/sciectl/src/internal/tx"
)

func runRebuildCommand(ctx context.Context, eng *tx.Engine, inv *Invocation) error {
	runner := rebuild.NewRunner(eng, os.Stdout)
	runner.RunAll(ctx, inv.DryRun)
	return nil
}
