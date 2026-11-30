package sqlext_test

import (
	"database/sql"

	"github.com/neumachen/sqlext"
)

// Column names and values shared by the typed scanning tests.
const (
	idColumn    = "id"
	nameColumn  = "name"
	otherColumn = "other"
	adaName     = "Ada"
)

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
