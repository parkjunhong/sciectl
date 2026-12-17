package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/parkjunhong/sciectl/src/internal/config"
	"github.com/parkjunhong/sciectl/src/internal/manifest"
)

// runInternalCommand implements internal zero-Python helper subcommands invoked by BASH_ENV hooks.
// Supported: __internal apply-shell-block --file <PATH> --id <BLOCK_ID>
func runInternalCommand(args []string) error {
	if len(args) == 0 {
		return errors.New("internal subcommand required")
	}
	switch args[0] {
	case "apply-shell-block":
		var targetFile, blockID string
		rest := args[1:]
		for i := 0; i < len(rest); i++ {
			tok := rest[i]
			switch {
			case tok == "--file" && i+1 < len(rest):
				i++
				targetFile = rest[i]
			case strings.HasPrefix(tok, "--file="):
				targetFile = strings.TrimPrefix(tok, "--file=")
			case tok == "--id" && i+1 < len(rest):
				i++
				blockID = rest[i]
			case strings.HasPrefix(tok, "--id="):
				blockID = strings.TrimPrefix(tok, "--id=")
			default:
				return fmt.Errorf("unknown __internal apply-shell-block arg: %s", tok)
			}
		}
		if strings.TrimSpace(targetFile) == "" || strings.TrimSpace(blockID) == "" {
			return errors.New("--file and --id are required")
		}
		bodyBytes, err := io.ReadAll(os.Stdin)
		if err != nil {
			return fmt.Errorf("read block body from stdin: %w", err)
		}
		return manifest.ApplyShellBlock(context.Background(), targetFile, blockID, string(bodyBytes), config.DetectOS())
	default:
		return fmt.Errorf("unknown internal subcommand: %s", args[0])
	}
}
