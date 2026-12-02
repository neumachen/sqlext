// Command mapped reads query results into maps with sqlext.MapRows, for when
// the columns are not known in advance. The values are the driver's values,
// unconverted, and SQL NULL is nil.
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
	"strings"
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

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "mapped:", err)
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

	stmt, err := sqlext.PrepareStatement(addressesQuery)
	if err != nil {
		return fmt.Errorf("prepare statement: %w", err)
	}

	columns, rows, err := queryMapped(ctx, db, stmt, "PT")
	if err != nil {
		return err
	}
	for _, row := range rows {
		fields := make([]string, 0, len(columns))
		for _, column := range columns {
			fields = append(fields, fmt.Sprintf("%s=%s", column, formatValue(row[sqlext.Column(column)])))
		}
		fmt.Println(strings.Join(fields, " "))
	}
	return nil
}

// queryMapped runs stmt with country bound for this call only and maps every
// row. A MappedRow has no column order, so the result column names are
// returned too, in the order of the SELECT list.
func queryMapped(
	ctx context.Context, db sqlext.DBQueryerContext, stmt sqlext.PreparedStatement, country string,
) (columns []string, mapped sqlext.MappedRows, err error) {
	rows, err := sqlext.QueryContext(ctx, db, stmt, sqlext.BindParameterValue("country", country))
	if err != nil {
		return nil, nil, fmt.Errorf("query addresses: %w", err)
	}
	// MapRows reads every row but leaves closing rows to the caller.
	defer func() { err = errors.Join(err, rows.Close()) }()

	columns, err = rows.Columns()
	if err != nil {
		return nil, nil, fmt.Errorf("read columns: %w", err)
	}
	mapped, err = sqlext.MapRows(rows)
	if err != nil {
		return nil, nil, fmt.Errorf("map rows: %w", err)
	}
	return columns, mapped, nil
}

// formatValue prints SQL NULL (nil) as NULL and quotes strings, so NULL and
// an empty string look different.
func formatValue(v any) string {
	switch v := v.(type) {
	case nil:
		return "NULL"
	case string:
		return fmt.Sprintf("%q", v)
	default:
		return fmt.Sprintf("%v", v)
	}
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
