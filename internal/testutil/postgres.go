package testutil

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RunWithPostgresSchema isolates integration tests in a temporary schema.
func RunWithPostgresSchema(run func() int) (code int) {
	dsn := os.Getenv("LF_TEST_PG_DSN")
	if dsn == "" {
		return run()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "test database connection setup failed")
		return 1
	}
	defer pool.Close()

	schema := "lf_test_" + strings.ToLower(rand.Text())
	identifier := pgx.Identifier{schema}.Sanitize()

	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+identifier); err != nil {
		fmt.Fprintln(os.Stderr, "create test schema failed:", err)
		return 1
	}

	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(
			context.Background(), 15*time.Second,
		)
		defer cleanupCancel()

		if _, err := pool.Exec(
			cleanupCtx, "DROP SCHEMA "+identifier+" CASCADE",
		); err != nil {
			fmt.Fprintln(os.Stderr, "drop test schema failed:", err)
			code = 1
		}
	}()

	if err := os.Setenv("LF_TEST_PG_DSN", withSchema(dsn, schema)); err != nil {
		fmt.Fprintln(os.Stderr, "set test database environment failed:", err)
		return 1
	}

	cancel()

	return run()
}

func withSchema(dsn, schema string) string {
	u, err := url.Parse(dsn)
	if err == nil && (u.Scheme == "postgres" || u.Scheme == "postgresql") {
		q := u.Query()
		q.Set("search_path", schema)
		u.RawQuery = q.Encode()
		return u.String()
	}

	return dsn + " search_path=" + schema
}
