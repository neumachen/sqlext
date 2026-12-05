# sqlext

[![CI](https://github.com/neumachen/sqlext/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/neumachen/sqlext/actions/workflows/ci.yml?query=branch%3Amain)
[![Go Reference](https://pkg.go.dev/badge/github.com/neumachen/sqlext.svg)](https://pkg.go.dev/github.com/neumachen/sqlext)
[![Go version](https://img.shields.io/github/go-mod/go-version/neumachen/sqlext?label=Go)](https://github.com/neumachen/sqlext/blob/main/go.mod)

sqlext is a small library on top of `database/sql` for PostgreSQL. It adds
named parameters, typed scanning of rows into your own structs and dynamic
mapping of rows into maps. Connections, transactions and rows stay with
`database/sql`.

## How sqlext fits

sqlext is for code that writes its own SQL and runs it through `database/sql`.
The columns a query selects define the record you read. A join, a projection
or the result of a database function can go into a Go struct written for that
query, with one explicit binding per result column.

[Let the Query Define the Record](https://neumachen.dev/articles/let-the-query-define-the-record/)

- [pgx](https://github.com/jackc/pgx) is a PostgreSQL driver and toolkit with
  its own native interface and an adapter for `database/sql`,
  [`pgx/v5/stdlib`](https://pkg.go.dev/github.com/jackc/pgx/v5/stdlib). Package
  [`pgx`](https://pkg.go.dev/github.com/jackc/pgx/v5) also has named arguments
  (`pgx.NamedArgs`) and row helpers such as `pgx.CollectRows` and
  `pgx.RowToStructByName`. sqlext works through `database/sql` with a driver
  you supply. See [PostgreSQL scope](#postgresql-scope) for the driver the
  tests use.
- [GORM](https://gorm.io/docs/) is an ORM with model-based CRUD, associations
  and migrations, and it can also
  [run raw SQL](https://gorm.io/docs/sql_builder.html). Where GORM offers
  model-driven persistence, sqlext reads result records that you define. You
  write the SQL and supply an explicit binding for each result column, and
  schema management, transactions and domain modeling stay with you.

## Installation

sqlext needs Go 1.24 or later (the `go` directive in `go.mod`). There is no
tagged release yet and the API may still change in breaking ways.

```sh
go get github.com/neumachen/sqlext@latest
```

sqlext does not register a database driver, so you import one yourself.
Outside its tests and example programs, its only dependency beyond the
standard library is `github.com/google/uuid`.

## PostgreSQL scope

- PostgreSQL is currently the only supported dialect. MySQL support is planned
  next. The named-parameter rewriting and the single-statement check follow
  PostgreSQL's lexical rules.
- Typed scanning converts the values that [lib/pq](https://github.com/lib/pq)
  returns. The tests use lib/pq only. You can use other drivers through
  `database/sql`, but they are untested and may return different values.
- The integration tests run against PostgreSQL 16. The legacy fixture tests
  also need PostGIS. Other server versions are not tested.
- Package [`postgres`](postgres/) holds value types for PostgreSQL types that
  have no exact Go counterpart: dates, times, timestamps, intervals, ranges,
  `cidr`, and text, bigint and uuid arrays.

## Named parameters

The snippet runs inside a function that returns an `error`. It needs the
`github.com/neumachen/sqlext` import, a `ctx context.Context` and a
`db *sql.DB` opened with a PostgreSQL driver, such as lib/pq.

```go
stmt, err := sqlext.PrepareStatement(
	"UPDATE addresses SET unit_number = @unit WHERE address_id = @id",
)
if err != nil {
	return err
}
// stmt.Revised(): UPDATE addresses SET unit_number = $1 WHERE address_id = $2

// A value bound on the statement is a default that every call sends.
if err := stmt.BindParameterValue("unit", "1A"); err != nil {
	return err
}

// Values passed to a call override the defaults for that call only.
if _, err := sqlext.ExecContext(ctx, db, stmt,
	sqlext.BindParameterValue("id", 7), // unit_number = '1A'
); err != nil {
	return err
}
if _, err := sqlext.ExecContext(ctx, db, stmt,
	sqlext.BindParameterValue("id", 8),
	sqlext.BindParameterValue("unit", nil), // NULL for this call only
); err != nil {
	return err
}
```

- Despite its name, `PrepareStatement` only rewrites the SQL text. It never
  contacts the database and does not create a server-side prepared statement.
  `ExecContext`, `QueryContext` and `QueryRowContext` send the rewritten SQL
  directly. A `*Statement` can be created once and shared between goroutines.
- Every occurrence of `@name` gets its own `$n`, and a value bound to a
  repeated name goes to every occurrence. Text inside string constants, quoted
  identifiers, comments and dollar-quoted strings is never rewritten. An
  operator that would combine with the `@`, as in `x<@name`, is rejected; write
  `x < @name`.
- A parameter with no value, neither a default nor a per-call value, is sent
  as NULL. Bind `nil` to send NULL explicitly, even over a default. To send a
  `sqlext.ColumnValue`, pass `value.DriverValue()`, which is `nil` for NULL.
- Binding a name that is not in the statement fails with `ErrUnknownParameter`.
  SQL with more than one statement fails with `ErrMultipleStatements`. Both
  errors come before the database is contacted.
- The executor can be a `*sql.DB`, `*sql.Tx` or `*sql.Conn`. You own
  transactions and returned rows. As in `database/sql`, `QueryRowContext`
  reports database errors from `Scan`.

## Typed record scanning

```go
import (
	"context"
	"errors"

	"github.com/neumachen/sqlext"
)

type Address struct {
	ID       int64
	Locality string
	Unit     sqlext.ColumnValue[string] // unit_number is nullable
}

// Bindings hold no row state: define them once and share them.
var addressFields = []sqlext.FieldBinding[Address]{
	sqlext.BindField("address_id", func(a *Address, v int64) error { a.ID = v; return nil }),
	sqlext.BindField("locality", func(a *Address, v string) error { a.Locality = v; return nil }),
	sqlext.BindNullableField("unit_number", func(a *Address, v sqlext.ColumnValue[string]) error {
		a.Unit = v
		return nil
	}),
}

// db can be a *sql.DB, *sql.Tx or *sql.Conn; stmt is any sqlext.PreparedStatement,
// such as the *sqlext.Statement that PrepareStatement returns.
func findAddresses(
	ctx context.Context, db sqlext.DBQueryerContext, stmt sqlext.PreparedStatement, country string,
) (result []Address, err error) {
	rows, err := sqlext.QueryContext(ctx, db, stmt, sqlext.BindParameterValue("country", country))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	scanner, err := sqlext.NewRowScanner(rows, addressFields...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a Address
		if err := scanner.Scan(&a); err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}
```

Here `stmt` comes from
`sqlext.PrepareStatement("SELECT address_id, locality, unit_number FROM addresses WHERE country = @country")`.

- `NewRowScanner` matches bindings to result columns one-to-one by exact name,
  not position, before reading any row. A missing, extra or invalid binding
  fails with an error wrapping `ErrColumnMapping`.
- You own the rows: call `rows.Next` before each `Scan`, check `rows.Err`
  after the loop, and close the rows. The scanner neither advances nor closes
  them.
- Each `Scan` builds a new zero record and copies it to the destination only
  when every setter succeeds. A field never keeps a value from an earlier row.
- NULL and zero values: `BindField` skips its setter for SQL NULL, so the field
  keeps its zero value and NULL looks the same as `""` or `0`. When NULL
  matters, use `BindNullableField`. Its setter receives a `ColumnValue[T]`, and
  `IsNull` tells NULL apart from a valid zero value. The zero `ColumnValue` is
  NULL, and `NewColumnValue` builds a non-NULL value.
- The setter's value type must be a member of `ColumnType`: the
  `database/sql` driver types, sized integers and floats, `json.RawMessage`,
  `uuid.UUID`, `sqlext.Numeric`, `netip.Prefix` and the types of package
  `postgres`. Values are not coerced between kinds; for example, a text column
  does not scan into `int64`. A value that a binding rejects fails with an
  error wrapping `ErrColumnType`. Convert to your own named types inside the
  setter.
- `BindColumn` and `BindNullableColumn` apply the same typed conversions to
  destinations that you pass directly to `rows.Scan`. `BindJSONColumn` decodes
  the `[]byte` that the driver returns for a `json` or `jsonb` column into a
  `json.RawMessage` or `time.Time`. To decode JSON into your own struct, bind
  the column as `[]byte` with `BindField` and call `json.Unmarshal` in the
  setter, as [`typed_example_test.go`](typed_example_test.go) does.

## Dynamic mapping

When the columns are not known in advance, `MapRows` reads every remaining row
into a `map[Column]any`, and `MapRow` reads only the next row. Like the
named-parameter snippet, this one runs inside a function that returns an
`error`. Besides `ctx` and `db`, it needs the `errors`, `fmt` and
`github.com/neumachen/sqlext` imports.

```go
rows, err := db.QueryContext(ctx, "SELECT address_id, unit_number FROM addresses")
if err != nil {
	return err
}
mapped, err := sqlext.MapRows(rows)
if err = errors.Join(err, rows.Close()); err != nil {
	return err
}
for _, row := range mapped {
	// (nil, true) for NULL, (nil, false) for a column the result lacks.
	unit, ok := row.Get("unit_number")
	fmt.Println(row["address_id"], unit, ok)
}
```

- Values are the driver's values, unconverted. SQL NULL is `nil`, and `[]byte`
  values are copies.
- Neither function closes the rows. With no next row, `MapRow` returns
  `sql.ErrNoRows`, or the iteration error if iteration failed.
- A name that labels more than one result column fails with an error wrapping
  `ErrColumnMapping`. Give such columns distinct aliases.

## Examples and API documentation

[`examples/`](examples/) holds small programs that run against a real
PostgreSQL server: [`typed`](examples/typed/main.go) for typed scanning with a
nullable column, and [`mapped`](examples/mapped/main.go) for dynamic mapping.
See [`examples/README.md`](examples/README.md) for how to run them.

These runnable examples run as part of `go test`. They use an in-memory test
driver and need no database:

- [`query_example_test.go`](query_example_test.go): a named query read into
  typed records, keeping NULL apart from an empty string.
- [`map_rows_example_test.go`](map_rows_example_test.go): dynamic mapping with
  `MapRows`.
- [`prepare_statement_example_test.go`](prepare_statement_example_test.go):
  statement defaults and per-call values.
- [`typed_example_test.go`](typed_example_test.go): shared bindings, a JSON
  column, and a query that reads only some columns.

Run only the examples with `go test -run Example .`. The full API is documented
in the doc comments of the root package and of package [`postgres`](postgres/).
In a checkout, read them with `go doc -all .` and `go doc -all ./postgres`.

## Development

### Tests

```sh
go test -race ./...
```

The default tests need no external database. They run through `database/sql`
with an in-memory test driver and cover rewriting, the single-statement check,
execution, scanning and a compile-time check of the typed API. If `SQLEXT_TEST_POSTGRES_DSN` or
`SQLEXT_TEST_POSTGRES_CLUSTER` is set without the `integration` build tag, the
tests fail rather than pass without a database.

### Formatting and linting

```sh
.dev/lint.sh check
```

This runs the same checks as CI: `golangci-lint fmt` (gofmt and goimports), the
stricter `gofumpt` and the linters in `.golangci.yml`, with both integration
build tags. It needs the golangci-lint and gofumpt versions pinned in
`.dev/lint.sh`. gofumpt versions format differently, so the script refuses any
other gofumpt version, and it warns about a different golangci-lint version.
`.dev/lint.sh fmt` formats the Go files changed since `HEAD`.

### Integration tests

The integration tests are built only with `-tags integration` and need Docker.
Point them only at a PostgreSQL instance created for the run. Before any test
uses the server, the tests check three things and fail if any check fails:
both `SQLEXT_TEST_POSTGRES_DSN` and `SQLEXT_TEST_POSTGRES_CLUSTER` are set, the
`cluster_name` that the server reports equals `SQLEXT_TEST_POSTGRES_CLUSTER`
and starts with `sqlext-test-`, and the `public` schema holds only the tables
the tests expect. These checks guard against the wrong server, but they cannot
prove that an instance is disposable. CI runs the tests as follows:

1. `.dev/test-postgres.sh up` starts PostgreSQL 16 on a loopback port and prints
   the path of a state file. The file holds `SQLEXT_TEST_POSTGRES_DSN` and
   `SQLEXT_TEST_POSTGRES_CLUSTER`.
2. With both variables exported, run `go test -tags integration -race -count=1 ./...`.
3. `.dev/test-postgres.sh down STATE_FILE` removes the instance.

The `integration pgfixtures` tags add legacy tests that need the PostGIS
fixtures in `.dev/migrations`. Run them against an instance started with
`up --fixtures`, with `SQLEXT_TEST_POSTGRES_IMAGE` set to a PostGIS image. See
[`testing.yml`](.github/workflows/testing.yml) for the exact steps and images.

## License

[Apache License 2.0](LICENSE)
