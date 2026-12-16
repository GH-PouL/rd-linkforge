package postgres

import (
	"os"
	"testing"

	"github.com/skskuzan/rd-linkforge/internal/testutil"
)

func TestMain(m *testing.M) {
	os.Exit(testutil.RunWithPostgresSchema(m.Run))
}
