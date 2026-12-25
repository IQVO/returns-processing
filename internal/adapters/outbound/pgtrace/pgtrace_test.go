package pgtrace

import (
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestRedactKeepsTheSQLStateAndDropsTheText(t *testing.T) {
	got := redact(&pgconn.PgError{Severity: "ERROR", Code: "22P02", Message: `invalid input "jane@example.com"`, Detail: "jane"})
	var pg *pgconn.PgError
	if !errors.As(got, &pg) || pg.Code != "22P02" || strings.Contains(got.Error()+pg.Detail, "jane") {
		t.Errorf("redact = %v", got)
	}
	if strings.Contains(redact(errors.New("jane")).Error(), "jane") {
		t.Error("a driver error text passed")
	}
	if !errors.Is(redact(pgx.ErrNoRows), pgx.ErrNoRows) || redact(nil) != nil {
		t.Error("sentinels must pass through")
	}
}
