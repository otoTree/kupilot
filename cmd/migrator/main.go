package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kubepilot/kubepilot/internal/migrations"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		log.Error("DATABASE_URL is required")
		os.Exit(2)
	}
	directory := os.Getenv("MIGRATIONS_DIR")
	if directory == "" {
		directory = "migrations"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		log.Error("create database pool", "error", err)
		os.Exit(1)
	}
	defer pool.Close()
	if err := migrations.Up(ctx, pool, directory); err != nil {
		log.Error("migration failed", "error", err)
		os.Exit(1)
	}
	if err := applyBootstrapAdmin(ctx, pool, loadBootstrapAdmin()); err != nil {
		log.Error("bootstrap administrator failed", "error", err)
		os.Exit(1)
	}
	log.Info("database schema is current")
}

type bootstrapAdminConfig struct {
	Enabled     bool
	OIDCSubject string
	Email       string
	DisplayName string
}

type bootstrapAdminExecutor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func loadBootstrapAdmin() bootstrapAdminConfig {
	return bootstrapAdminConfig{
		Enabled:     strings.EqualFold(strings.TrimSpace(os.Getenv("KUPILOT_BOOTSTRAP_ADMIN_ENABLED")), "true"),
		OIDCSubject: strings.TrimSpace(os.Getenv("KUPILOT_BOOTSTRAP_ADMIN_SUBJECT")),
		Email:       strings.TrimSpace(os.Getenv("KUPILOT_BOOTSTRAP_ADMIN_EMAIL")),
		DisplayName: strings.TrimSpace(os.Getenv("KUPILOT_BOOTSTRAP_ADMIN_DISPLAY_NAME")),
	}
}

func applyBootstrapAdmin(ctx context.Context, db bootstrapAdminExecutor, cfg bootstrapAdminConfig) error {
	if !cfg.Enabled {
		return nil
	}
	if cfg.OIDCSubject == "" || len(cfg.OIDCSubject) > 512 {
		return fmt.Errorf("bootstrap administrator OIDC subject is required and must be at most 512 bytes")
	}
	tag, err := db.Exec(ctx, `UPDATE users SET
idp_subject=$1,
email=COALESCE(NULLIF($2,''),email),
display_name=COALESCE(NULLIF($3,''),display_name),
updated_at=CASE WHEN idp_subject IS DISTINCT FROM $1 OR email IS DISTINCT FROM COALESCE(NULLIF($2,''),email) OR display_name IS DISTINCT FROM COALESCE(NULLIF($3,''),display_name) THEN now() ELSE updated_at END,
resource_version=resource_version+CASE WHEN idp_subject IS DISTINCT FROM $1 OR email IS DISTINCT FROM COALESCE(NULLIF($2,''),email) OR display_name IS DISTINCT FROM COALESCE(NULLIF($3,''),display_name) THEN 1 ELSE 0 END
WHERE id='00000000-0000-0000-0000-000000000001'`, cfg.OIDCSubject, cfg.Email, cfg.DisplayName)
	if err != nil {
		return fmt.Errorf("map bootstrap administrator identity: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("bootstrap administrator seed user is unavailable")
	}
	return nil
}
