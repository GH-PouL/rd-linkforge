package testutil

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestWithSchema(t *testing.T) {
	tests := []struct {
		dsn  string
		want string
	}{
		{
			"postgres://localhost/db?sslmode=disable",
			"postgres://localhost/db?search_path=test_schema&sslmode=disable",
		},
		{
			"host=localhost dbname=db",
			"host=localhost dbname=db search_path=test_schema",
		},
	}

	for _, tt := range tests {
		if got := withSchema(tt.dsn, "test_schema"); got != tt.want {
			t.Errorf("withSchema() = %q, want %q", got, tt.want)
		}
	}
}

func TestRunWithoutPostgres(t *testing.T) {
	t.Setenv("LF_TEST_PG_DSN", "")

	if code := RunWithPostgresSchema(func() int { return 7 }); code != 7 {
		t.Errorf("exit code = %d, want 7", code)
	}
}

func TestPostgresSchemaIsolation(t *testing.T) {
	dsn := os.Getenv("LF_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("LF_TEST_PG_DSN is not set")
	}
	t.Setenv("LF_TEST_PG_DSN", dsn)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var schema string

	code := RunWithPostgresSchema(func() int {
		isolated, err := pgxpool.New(ctx, os.Getenv("LF_TEST_PG_DSN"))
		if err != nil {
			t.Error(err)
			return 1
		}
		defer isolated.Close()

		if err := isolated.QueryRow(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
			t.Error(err)
			return 1
		}

		if !strings.HasPrefix(schema, "lf_test_") {
			t.Errorf("unexpected schema: %q", schema)
			return 1
		}

		return 0
	})

	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}

	var exists bool
	err = pool.QueryRow(ctx,
		"SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = $1)",
		schema,
	).Scan(&exists)

	if err != nil {
		t.Fatal(err)
	}

	if exists {
		t.Error("temporary schema was not removed")
	}
}
