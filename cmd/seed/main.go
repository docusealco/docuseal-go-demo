// Command seed creates the demo accounts.
package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"time"

	"github.com/joho/godotenv"
	"golang.org/x/crypto/bcrypt"

	"github.com/docusealco/esignature-go-demo/internal/config"
	"github.com/docusealco/esignature-go-demo/internal/database"
	"github.com/docusealco/esignature-go-demo/internal/demo"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))

	if err := run(); err != nil {
		slog.Error("seed failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	if err := godotenv.Load(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	pool, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	hash, err := bcrypt.GenerateFromPassword([]byte(demo.Password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	queries := database.New(pool)
	for _, account := range demo.Accounts {
		err := queries.UpsertAccount(ctx, database.UpsertAccountParams{
			Name:         account.Name,
			Email:        account.Email,
			PasswordHash: string(hash),
		})
		if err != nil {
			return err
		}
		slog.Info("demo account is ready", "email", account.Email, "password", demo.Password)
	}

	return nil
}
