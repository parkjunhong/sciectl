package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/parkjunhong/sciectl/src/internal/app"
	"github.com/parkjunhong/sciectl/src/internal/tx"
)

func runRefreshCommand(ctx context.Context, eng *tx.Engine, _ *Invocation) error {
	cacheDir := eng.Config().CompletionCacheDir()
	writeOutLine(fmt.Sprintf("🔄 [sciectl] 자동완성 캐시 최신화 중... (%s)", cacheDir))

	spinner := NewStepSpinner()
	spinner.Start("자동완성 카탈로그 및 컴포넌트 캐시 갱신 중")
	summary, diffs, err := app.RefreshCacheWithDiff(ctx, eng.Config(), eng)
	spinner.StopClear()
	if err != nil {
		return err
	}

	writeOutLine("✅ [sciectl] " + summary)
	if len(diffs) == 0 {
		writeOutLine("ℹ️  [sciectl] 갱신된 내용이 없습니다. 모든 캐시가 이미 최신 상태입니다.")
		return nil
	}

	isTTY := term.IsTerminal(int(os.Stdout.Fd()))
	writeOutLine(fmt.Sprintf("📝 [sciectl] 변경된 항목 (%d개 파일):", len(diffs)))
	for _, entry := range diffs {
		writeOutLine("")
		printUnifiedDiff(entry.Path, entry.Lines, isTTY)
	}
	return nil
}

func printUnifiedDiff(relPath string, lines []string, color bool) {
	cBold, cCyan, cGreen, cRed, cReset := "", "", "", "", ""
	if color {
		cBold = "\033[1m"
		cCyan = "\033[1;36m"
		cGreen = "\033[1;32m"
		cRed = "\033[1;31m"
		cReset = "\033[0m"
	}
	writeOutLine(fmt.Sprintf("%sdiff --git a/%s b/%s%s", cBold, relPath, relPath, cReset))
	for _, ln := range lines {
		switch {
		case strings.HasPrefix(ln, "--- "), strings.HasPrefix(ln, "+++ "):
			writeOutLine(cBold + ln + cReset)
		case strings.HasPrefix(ln, "@@ "):
			writeOutLine(cCyan + ln + cReset)
		case strings.HasPrefix(ln, "+"):
			writeOutLine(cGreen + ln + cReset)
		case strings.HasPrefix(ln, "-"):
			writeOutLine(cRed + ln + cReset)
		default:
			writeOutLine(ln)
		}
	}
}
