package sqlext_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
)

func ExampleMapRows() {
	// The fixture returns these rows for any query, so the example needs no
	// database.
	db := sql.OpenDB(scantest.Connector(&scantest.Fixture{
		Columns: []string{"address_id", "unit_number"},
		Values:  [][]driver.Value{{int64(1), "3B"}, {int64(2), nil}},
	}))
	rows, err := db.QueryContext(context.Background(), "SELECT address_id, unit_number FROM addresses ORDER BY address_id")
	if err != nil {
		fmt.Println(errors.Join(err, db.Close()))
		return
	}
	// MapRows reads every remaining row but leaves closing rows to the caller.
	mapped, err := sqlext.MapRows(rows)
	if err = errors.Join(err, rows.Close(), db.Close()); err != nil {
		fmt.Println(err)
		return
	}
	for _, row := range mapped {
		// Values are the driver's values, unconverted; SQL NULL is nil. Get
		// tells a NULL column apart from one the result does not have.
		unit, hasUnit := row.Get("unit_number")
		_, hasLocality := row.Get("locality")
		fmt.Printf("address_id=%v unit_number=%v (column present: %t) locality present: %t\n",
			row["address_id"], unit, hasUnit, hasLocality)
	}
	// Output:
	// address_id=1 unit_number=3B (column present: true) locality present: false
	// address_id=2 unit_number=<nil> (column present: true) locality present: false
}
