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

// exampleAddress holds the columns the example reads from the addresses table
// of the test fixtures in .dev/migrations. unit_number is nullable, so Unit
// keeps SQL NULL apart from an empty unit number.
type exampleAddress struct {
	ID       int64
	Locality string
	Unit     sqlext.ColumnValue[string]
}

// The bindings hold no row state, so they are defined once and shared by every
// query that reads addresses.
var exampleAddressFields = []sqlext.FieldBinding[exampleAddress]{
	sqlext.BindField("address_id", func(a *exampleAddress, v int64) error { a.ID = v; return nil }),
	sqlext.BindField("locality", func(a *exampleAddress, v string) error { a.Locality = v; return nil }),
	sqlext.BindNullableField("unit_number", func(a *exampleAddress, v sqlext.ColumnValue[string]) error { a.Unit = v; return nil }),
}

// findAddresses runs stmt with country bound for this call only and reads every
// row into an exampleAddress. It owns the rows it opens, so it closes them on
// every path and reports the iteration and close errors.
func findAddresses(
	ctx context.Context, db sqlext.DBQueryerContext, stmt sqlext.PreparedStatement, country string,
) (result []exampleAddress, err error) {
	rows, err := sqlext.QueryContext(ctx, db, stmt, sqlext.BindParameterValue("country", country))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	scanner, err := sqlext.NewRowScanner(rows, exampleAddressFields...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a exampleAddress
		if err := scanner.Scan(&a); err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}

func ExampleQueryContext() {
	stmt, err := sqlext.PrepareStatement(
		"SELECT address_id, locality, unit_number FROM addresses WHERE country = @country ORDER BY address_id",
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(stmt.Revised())

	// With PostgreSQL, db comes from sql.Open with a registered driver. The
	// fixture returns these rows for any query, so the example needs no
	// database.
	db := sql.OpenDB(scantest.Connector(&scantest.Fixture{
		Columns: []string{"address_id", "locality", "unit_number"},
		Values: [][]driver.Value{
			{int64(1), "Lisbon", "3B"},
			{int64(2), "Porto", nil},
			{int64(3), "Braga", ""},
		},
	}))
	addresses, err := findAddresses(context.Background(), db, stmt, "PT")
	if err = errors.Join(err, db.Close()); err != nil {
		fmt.Println(err)
		return
	}
	for _, a := range addresses {
		if a.Unit.IsNull() {
			fmt.Printf("%d %s: unit NULL\n", a.ID, a.Locality)
			continue
		}
		fmt.Printf("%d %s: unit %q\n", a.ID, a.Locality, a.Unit.Value())
	}
	// Output:
	// SELECT address_id, locality, unit_number FROM addresses WHERE country = $1 ORDER BY address_id
	// 1 Lisbon: unit "3B"
	// 2 Porto: unit NULL
	// 3 Braga: unit ""
}
