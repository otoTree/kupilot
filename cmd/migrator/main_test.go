package main

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

type bootstrapExecutor struct {
	called bool
	args   []any
	err    error
	rows   int
}

func (e *bootstrapExecutor) Exec(_ context.Context, _ string, args ...any) (pgconn.CommandTag, error) {
	e.called = true
	e.args = args
	if e.err != nil {
		return pgconn.CommandTag{}, e.err
	}
	return pgconn.NewCommandTag("UPDATE " + string(rune('0'+e.rows))), nil
}

func TestApplyBootstrapAdminIsExplicitAndIdempotent(t *testing.T) {
	db := &bootstrapExecutor{rows: 1}
	if err := applyBootstrapAdmin(context.Background(), db, bootstrapAdminConfig{}); err != nil || db.called {
		t.Fatalf("disabled bootstrap changed state: called=%v err=%v", db.called, err)
	}
	cfg := bootstrapAdminConfig{Enabled: true, OIDCSubject: "idp-user-42", Email: "admin@example.com", DisplayName: "Final Validator"}
	if err := applyBootstrapAdmin(context.Background(), db, cfg); err != nil {
		t.Fatal(err)
	}
	if !db.called || len(db.args) != 3 || db.args[0] != cfg.OIDCSubject {
		t.Fatalf("unexpected bootstrap update: %#v", db.args)
	}
}

func TestApplyBootstrapAdminRejectsInvalidOrMissingSeed(t *testing.T) {
	for _, cfg := range []bootstrapAdminConfig{{Enabled: true}, {Enabled: true, OIDCSubject: string(make([]byte, 513))}} {
		if err := applyBootstrapAdmin(context.Background(), &bootstrapExecutor{rows: 1}, cfg); err == nil {
			t.Fatal("invalid bootstrap subject was accepted")
		}
	}
	if err := applyBootstrapAdmin(context.Background(), &bootstrapExecutor{rows: 0}, bootstrapAdminConfig{Enabled: true, OIDCSubject: "subject"}); err == nil {
		t.Fatal("missing seed user was accepted")
	}
	if err := applyBootstrapAdmin(context.Background(), &bootstrapExecutor{rows: 1, err: errors.New("duplicate")}, bootstrapAdminConfig{Enabled: true, OIDCSubject: "subject"}); err == nil {
		t.Fatal("database failure was ignored")
	}
}
