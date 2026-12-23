package cmd

import (
	"context"
	"os"
	"os/signal"

	"github.com/nikon-63/TrustSSH/cli/internal/account"
	"github.com/nikon-63/TrustSSH/cli/internal/config"
)

func Account() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return account.Run(ctx, cfg)
}
