# Examples

Two small programs that use sqlext against a real PostgreSQL server through
the [lib/pq](https://github.com/lib/pq) driver:

- [`typed`](typed/main.go) binds a named parameter for one call and reads
  each row into a struct with `NewRowScanner`. A nullable column is read as a
  `ColumnValue[string]`, which keeps SQL NULL apart from an empty string.
- [`mapped`](mapped/main.go) runs the same query and reads the rows into maps
  with `MapRows`, for when the columns are not known in advance. The values
  are the driver's values, unconverted, and SQL NULL is `nil`.

## Assumptions

- `SQLEXT_EXAMPLE_DSN` holds a lib/pq connection string, either a URL
  (`postgres://user:password@host:port/database?sslmode=disable`) or
  key=value pairs. The programs never print it, and they replace connection
  errors, which can quote parts of it, with a fixed message.
- The query only reads constant rows from a `VALUES` list with explicit
  types. It needs no tables or other setup and changes nothing, so any
  database you can connect to will do.

## Running

From the repository root:

```sh
export SQLEXT_EXAMPLE_DSN='postgres://...'
go run ./examples/typed
go run ./examples/mapped
```

If you have no PostgreSQL server at hand, the test harness can start a
disposable one in Docker and remove it afterwards:

```sh
state=$(.dev/test-postgres.sh up)
export SQLEXT_EXAMPLE_DSN=$(sed -n 's/^SQLEXT_TEST_POSTGRES_DSN=//p' "$state")
go run ./examples/typed
go run ./examples/mapped
.dev/test-postgres.sh down "$state"
```

## Sample output

`go run ./examples/typed`:

```text
1 Lisbon: unit "3B"
2 Porto: unit NULL
3 Braga: unit ""
```

`go run ./examples/mapped`:

```text
address_id=1 locality="Lisbon" unit_number="3B"
address_id=2 locality="Porto" unit_number=NULL
address_id=3 locality="Braga" unit_number=""
```

Both programs ask only for addresses in Portugal (`@country` is `'PT'`), so
the Madrid row is left out.
