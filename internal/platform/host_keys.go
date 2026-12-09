package platform

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

var (
	ErrHostKeyNotFound = errors.New("SSH host is not registered")
	ErrHostKeyChanged  = errors.New("SSH host key fingerprint changed")
)

func (s *Store) Get(ctx context.Context, address string) (string, error) {
	host, port, err := splitHostAddress(address)
	if err != nil {
		return "", err
	}
	var fingerprint string
	err = s.DB.QueryRow(ctx, `SELECT COALESCE(host_key_fingerprint,'') FROM hosts WHERE address=$1 AND ssh_port=$2`, host, port).Scan(&fingerprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrHostKeyNotFound
	}
	return fingerprint, err
}

func (s *Store) Pin(ctx context.Context, address, fingerprint string) error {
	host, port, err := splitHostAddress(address)
	if err != nil || strings.TrimSpace(fingerprint) == "" {
		return ErrInvalidInput
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var hostID, current string
	err = tx.QueryRow(ctx, `SELECT id,COALESCE(host_key_fingerprint,'') FROM hosts WHERE address=$1 AND ssh_port=$2 FOR UPDATE`, host, port).Scan(&hostID, &current)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrHostKeyNotFound
	}
	if err != nil {
		return err
	}
	if current != "" && current != fingerprint {
		return ErrHostKeyChanged
	}
	if current == "" {
		if _, err = tx.Exec(ctx, `UPDATE hosts SET host_key_fingerprint=$1,updated_at=now(),resource_version=resource_version+1 WHERE id=$2`, fingerprint, hostID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func splitHostAddress(address string) (string, int, error) {
	address = strings.TrimSpace(address)
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return "", 0, fmt.Errorf("%w: invalid host address", ErrInvalidInput)
	}
	port, err := strconv.Atoi(portText)
	if host == "" || err != nil || port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("%w: invalid host address", ErrInvalidInput)
	}
	return host, port, nil
}
