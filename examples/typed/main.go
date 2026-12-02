// Command typed reads query results into a struct with sqlext's typed
// scanner. It binds a named parameter for one call and keeps a nullable
// column's SQL NULL apart from an empty string.
//
// It connects with the lib/pq driver to the PostgreSQL server named by the
// SQLEXT_EXAMPLE_DSN environment variable. The query reads constant rows from
// a VALUES list, so it needs no tables and changes nothing.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"

	_ "github.com/lib/pq" // registers the "postgres" driver with database/sql

	"github.com/neumachen/sqlext"
)

// The VALUES list stands in for an addresses table. Every column has an
// explicit type, so PostgreSQL does not have to infer one.
const addressesQuery = `SELECT address_id, locality, unit_number
FROM (VALUES
	(1::bigint, 'Lisbon'::text, '3B'::text, 'PT'::text),
	(2::bigint, 'Porto'::text, NULL::text, 'PT'::text),
	(3::bigint, 'Braga'::text, ''::text, 'PT'::text),
	(4::bigint, 'Madrid'::text, '1A'::text, 'ES'::text)
) AS addresses (address_id, locality, unit_number, country)
WHERE country = @country
ORDER BY address_id`

// timeout bounds the whole run, so an unreachable server fails instead of hanging.
const timeout = 30 * time.Second

type address struct {
	ID       int64
	Locality string
	Unit     sqlext.ColumnValue[string] // unit_number is nullable
}

// The bindings hold no row state, so they are defined once and shared.
var addressFields = []sqlext.FieldBinding[address]{
	sqlext.BindField("address_id", func(a *address, v int64) error { a.ID = v; return nil }),
	sqlext.BindField("locality", func(a *address, v string) error { a.Locality = v; return nil }),
	sqlext.BindNullableField("unit_number", func(a *address, v sqlext.ColumnValue[string]) error {
		a.Unit = v
		return nil
	}),
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "typed:", err)
		os.Exit(1)
	}
}

func run() (err error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	db, err := connect(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()

	// PrepareStatement only rewrites @country to $1; it does not contact the
	// database.
	stmt, err := sqlext.PrepareStatement(addressesQuery)
	if err != nil {
		return fmt.Errorf("prepare statement: %w", err)
	}

	addresses, err := findAddresses(ctx, db, stmt, "PT")
	if err != nil {
		return err
	}
	for _, a := range addresses {
		if a.Unit.IsNull() {
			fmt.Printf("%d %s: unit NULL\n", a.ID, a.Locality)
			continue
		}
		fmt.Printf("%d %s: unit %q\n", a.ID, a.Locality, a.Unit.Value())
	}
	return nil
}

// findAddresses runs stmt with country bound for this call only. It owns the
// rows it opens, so it closes them on every path and reports the iteration
// and close errors.
func findAddresses(
	ctx context.Context, db sqlext.DBQueryerContext, stmt sqlext.PreparedStatement, country string,
) (result []address, err error) {
	rows, err := sqlext.QueryContext(ctx, db, stmt, sqlext.BindParameterValue("country", country))
	if err != nil {
		return nil, fmt.Errorf("query addresses: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	scanner, err := sqlext.NewRowScanner(rows, addressFields...)
	if err != nil {
		return nil, fmt.Errorf("map columns: %w", err)
	}
	for rows.Next() {
		var a address
		if err := scanner.Scan(&a); err != nil {
			return nil, fmt.Errorf("scan address: %w", err)
		}
		result = append(result, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate addresses: %w", err)
	}
	return result, nil
}

// connect opens and checks a connection to SQLEXT_EXAMPLE_DSN. Errors from
// opening or pinging can quote parts of the DSN, such as the password in a
// malformed URL, so they are replaced with a message that names only the
// variable.
func connect(ctx context.Context) (*sql.DB, error) {
	dsn := os.Getenv("SQLEXT_EXAMPLE_DSN")
	if dsn == "" {
		return nil, errors.New("SQLEXT_EXAMPLE_DSN is not set; set it to a PostgreSQL connection string")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, errors.New("cannot use SQLEXT_EXAMPLE_DSN; check that it is a valid PostgreSQL connection string")
	}
	if err := db.PingContext(ctx); err != nil {
		return nil, errors.Join(
			errors.New("cannot connect with SQLEXT_EXAMPLE_DSN; check the connection string and that the server is running"),
			db.Close(),
		)
	}
	return db, nil
}
