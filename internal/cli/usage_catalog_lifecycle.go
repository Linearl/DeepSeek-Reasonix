package cli

import (
	"context"
	"log/slog"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/skill"
	"reasonix/internal/stats"
)

func closeCLIUsageCatalogs() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := skill.FlushUsage(ctx, config.StatsDir()); err != nil {
		slog.Warn("cli: skill usage flush incomplete", "err", err)
	}
	_ = stats.Flush(ctx, config.StatsDir())
	_ = stats.CloseUsageCatalogs(ctx)
}
