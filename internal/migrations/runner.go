package migrations

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type File struct {
	Version  int64
	Name     string
	Checksum string
	UpSQL    string
}

func Load(directory string) ([]File, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	files := make([]File, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		if !ok {
			return nil, fmt.Errorf("migration %q has no numeric prefix", entry.Name())
		}
		version, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("migration %q: %w", entry.Name(), err)
		}
		contents, err := os.ReadFile(filepath.Join(directory, entry.Name()))
		if err != nil {
			return nil, err
		}
		up, err := upSection(string(contents))
		if err != nil {
			return nil, fmt.Errorf("migration %q: %w", entry.Name(), err)
		}
		digest := sha256.Sum256(contents)
		files = append(files, File{Version: version, Name: entry.Name(), Checksum: hex.EncodeToString(digest[:]), UpSQL: up})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Version < files[j].Version })
	for index := 1; index < len(files); index++ {
		if files[index-1].Version == files[index].Version {
			return nil, fmt.Errorf("duplicate migration version %d", files[index].Version)
		}
	}
	return files, nil
}

func Up(ctx context.Context, pool *pgxpool.Pool, directory string) error {
	files, err := Load(directory)
	if err != nil {
		return err
	}
	connection, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer connection.Release()
	const lockName = "kubepilot-schema-migrations"
	if _, err = connection.Exec(ctx, `SELECT pg_advisory_lock(hashtext($1))`, lockName); err != nil {
		return fmt.Errorf("acquire migration lock: %w", err)
	}
	defer func() {
		unlockContext, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = connection.Exec(unlockContext, `SELECT pg_advisory_unlock(hashtext($1))`, lockName)
	}()
	if _, err := connection.Exec(ctx, `CREATE TABLE IF NOT EXISTS kupilot_schema_migrations(version bigint PRIMARY KEY,filename text NOT NULL,checksum text NOT NULL,applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	for _, file := range files {
		var checksum string
		err := connection.QueryRow(ctx, `SELECT checksum FROM kupilot_schema_migrations WHERE version=$1`, file.Version).Scan(&checksum)
		if err == nil {
			if checksum != file.Checksum {
				return fmt.Errorf("migration %s checksum changed after application", file.Name)
			}
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("check migration %s: %w", file.Name, err)
		}
		tx, err := connection.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, file.UpSQL); err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO kupilot_schema_migrations(version,filename,checksum) VALUES($1,$2,$3)`, file.Version, file.Name, file.Checksum)
		}
		if err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("apply %s: %w", file.Name, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		fmt.Printf("applied %s\n", file.Name)
	}
	return nil
}

func upSection(contents string) (string, error) {
	const upMarker = "-- +goose Up"
	const downMarker = "-- +goose Down"
	start := strings.Index(contents, upMarker)
	if start < 0 {
		return "", fmt.Errorf("missing %q marker", upMarker)
	}
	start += len(upMarker)
	end := strings.Index(contents[start:], downMarker)
	if end < 0 {
		return "", fmt.Errorf("missing %q marker", downMarker)
	}
	return strings.TrimSpace(contents[start : start+end]), nil
}
