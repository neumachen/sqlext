package postgres_test

import (
	"database/sql"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/stretchr/testify/require"
)

// The test packages of sqlext and postgres cannot share test files, so these
// small helpers repeat ones in package sqlext's tests. The fake driver they
// scan from is shared through internal/scantest instead.

// Column names shared by the typed scanning tests.
const (
	idColumn    = "id"
	otherColumn = "other"
)

// highPrecisionText has more significant digits than a float64 holds and is
// far beyond the integer types.
const highPrecisionText = "123456789012345678901234567890.123456789012345678901234567890"

// scanBindings scans the current row straight into bindings, which must be
// listed in result-column order: database/sql calls each binding's Scan
// method, so tests check the binders themselves, without RowScanner and
// without matching by name.
func scanBindings(rows *sql.Rows, bindings []sqlext.ColumnScanner) error {
	destinations := make([]any, len(bindings))
	for i, binding := range bindings {
		destinations[i] = binding
	}
	return rows.Scan(destinations...)
}

func mustParseNumeric(t *testing.T, text string) sqlext.Numeric {
	t.Helper()
	n, err := sqlext.ParseNumeric(text)
	require.NoError(t, err)
	return n
}

func prepareStatement(t *testing.T, query string) *sqlext.Statement {
	t.Helper()
	ps, err := sqlext.PrepareStatement(query)
	require.NoError(t, err)
	return ps
}
