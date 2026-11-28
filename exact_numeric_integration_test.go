//go:build integration

package sqlext_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/neumachen/sqlext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// createExactNumericProbeTable creates a table with the probe prefix that
// sqlext.OpenDisposablePostgres accepts, with an amount column of the given
// numeric type.
func createExactNumericProbeTable(t *testing.T, db *sql.DB, amountType string) string {
	t.Helper()
	table := fmt.Sprintf("sqlext_exec_it_exact_numeric_%d", time.Now().UnixNano())
	_, err := db.ExecContext(testContext(t), "CREATE TABLE "+table+" (tag text PRIMARY KEY, amount "+amountType+")")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), "DROP TABLE "+table)
		assert.NoError(t, err)
	})
	return table
}

type exactNumericRow struct {
	Tag    string
	Amount sqlext.ColumnValue[sqlext.Numeric]
}

// insertNumerics binds each amount through DriverValue and the documented
// @amount::numeric cast.
func insertNumerics(t *testing.T, db *sql.DB, table string, values map[string]sqlext.ColumnValue[sqlext.Numeric]) {
	t.Helper()
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, amount) VALUES (@tag, @amount::numeric)")
	for tag, value := range values {
		_, err := sqlext.ExecContext(testContext(t), db, insert,
			sqlext.BindParameterValue("tag", tag), sqlext.BindParameterValue("amount", value.DriverValue()))
		require.NoError(t, err, tag)
	}
}

// scanNumerics reads every row through a RowScanner, resetting the record to
// a stale value before each row so that NULL must clear it.
func scanNumerics(t *testing.T, db *sql.DB, table string) []exactNumericRow {
	t.Helper()
	rows, err := sqlext.QueryContext(testContext(t), db,
		prepareStatement(t, "SELECT tag, amount FROM "+table+" ORDER BY tag"))
	require.NoError(t, err)
	// Rows close themselves when Next returns false; the deferred Close covers
	// a failure inside the loop.
	defer func() { require.NoError(t, rows.Close()) }()
	var record exactNumericRow
	scanner, err := sqlext.NewRowScanner(rows, sqlext.DefineColumnBinders(
		sqlext.BindColumn("tag", func(v string) error { record.Tag = v; return nil }),
		sqlext.BindNullableColumn("amount", func(v sqlext.ColumnValue[sqlext.Numeric]) error { record.Amount = v; return nil }),
	))
	require.NoError(t, err)
	var scanned []exactNumericRow
	for rows.Next() {
		record = exactNumericRow{Amount: sqlext.NewColumnValue(mustParseNumeric(t, "-1.5"))}
		require.NoError(t, scanner.Scan())
		scanned = append(scanned, record)
	}
	require.NoError(t, rows.Err())
	return scanned
}

// Exact decimals travel to PostgreSQL as the text DriverValue returns, cast to
// numeric, and come back as the text lib/pq returns, with every digit and the
// scale intact. The zero Numeric and SQL NULL stay apart in both directions.
func TestPostgresExactNumericRoundTrip(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createExactNumericProbeTable(t, db, "numeric")
	ctx := testContext(t)
	// The tags sort in the order of the cases. stored is the server's text,
	// or empty for SQL NULL.
	cases := []struct {
		tag    string
		sent   sqlext.ColumnValue[sqlext.Numeric]
		stored string
	}{
		{"a high precision", sqlext.NewColumnValue(mustParseNumeric(t, highPrecisionText)), highPrecisionText},
		{"b negative", sqlext.NewColumnValue(mustParseNumeric(t, "-98765432109876543210.000000000000000000001")),
			"-98765432109876543210.000000000000000000001"},
		{"c zero scale 4", sqlext.NewColumnValue(mustParseNumeric(t, zeroScale4Text)), zeroScale4Text},
		{"d beyond uint64", sqlext.NewColumnValue(mustParseNumeric(t, "18446744073709551616")), "18446744073709551616"},
		{"e zero Numeric", sqlext.NewColumnValue(sqlext.Numeric{}), "0"},
		{"f null", sqlext.ColumnValue[sqlext.Numeric]{}, ""},
	}
	args := make(map[string]sqlext.ColumnValue[sqlext.Numeric], len(cases))
	for _, c := range cases {
		args[c.tag] = c.sent
	}
	insertNumerics(t, db, table, args)

	want := make([]exactNumericRow, 0, len(cases))
	for _, c := range cases {
		var stored sql.NullString
		var exact sql.NullBool
		require.NoError(t, db.QueryRowContext(ctx,
			"SELECT amount::text, amount = $1::numeric FROM "+table+" WHERE tag = $2", c.sent.DriverValue(), c.tag).
			Scan(&stored, &exact))
		row := exactNumericRow{Tag: c.tag}
		if c.stored == "" {
			assert.False(t, stored.Valid, "%s: the zero ColumnValue is stored as SQL NULL", c.tag)
		} else {
			assert.Equal(t, sql.NullString{String: c.stored, Valid: true}, stored, "%s: the server stores the text unchanged", c.tag)
			assert.Equal(t, sql.NullBool{Bool: true, Valid: true}, exact, "%s: the server stores the exact value", c.tag)
			row.Amount = sqlext.NewColumnValue(mustParseNumeric(t, c.stored))
		}
		want = append(want, row)
	}
	assert.Equal(t, want, scanNumerics(t, db, table))
}

// A column with a scale rounds on the server, not in Go: the values sent keep
// their text, and the values read back carry the column's scale. A value
// beyond the column's precision is rejected by the server.
func TestPostgresExactNumericServerCoercion(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createExactNumericProbeTable(t, db, "numeric(10,2)")
	sent := map[string]string{
		"a rounds half up":  "1.005",
		"b negative rounds": "-1.234",
		"c pads scale":      "2.5",
		"d whole":           "7",
	}
	args := make(map[string]sqlext.ColumnValue[sqlext.Numeric], len(sent))
	for tag, text := range sent {
		args[tag] = sqlext.NewColumnValue(mustParseNumeric(t, text))
		assert.Equal(t, text, args[tag].DriverValue(), "%s: Go sends the text unchanged", tag)
	}
	insertNumerics(t, db, table, args)

	assert.Equal(t, []exactNumericRow{
		{Tag: "a rounds half up", Amount: sqlext.NewColumnValue(mustParseNumeric(t, "1.01"))},
		{Tag: "b negative rounds", Amount: sqlext.NewColumnValue(mustParseNumeric(t, "-1.23"))},
		{Tag: "c pads scale", Amount: sqlext.NewColumnValue(mustParseNumeric(t, "2.50"))},
		{Tag: "d whole", Amount: sqlext.NewColumnValue(mustParseNumeric(t, "7.00"))},
	}, scanNumerics(t, db, table))

	_, err := sqlext.ExecContext(testContext(t), db,
		prepareStatement(t, "INSERT INTO "+table+" (tag, amount) VALUES (@tag, @amount::numeric)"),
		sqlext.BindParameterValue("tag", "overflow"),
		sqlext.BindParameterValue("amount", sqlext.NewColumnValue(mustParseNumeric(t, "123456789.5")).DriverValue()))
	var pqErr *pq.Error
	require.ErrorAs(t, err, &pqErr, "the server, not Go, rejects the value")
	assert.Equal(t, pq.ErrorCode("22003"), pqErr.Code, "numeric_value_out_of_range")
}

// Scan keeps the scale of each result column exactly as the server reports
// it, and lib/pq returns numeric as text in a []byte, which ColumnValue
// parses as a plain sql.Scanner destination.
func TestPostgresExactNumericResultScale(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)

	var raw any
	require.NoError(t, db.QueryRowContext(ctx, "SELECT 1.50::numeric").Scan(&raw))
	assert.Equal(t, []byte("1.50"), raw, "lib/pq returns numeric as text")

	for query, want := range map[string]string{
		"SELECT 1.50::numeric":         "1.50",
		"SELECT 2.5::numeric(10,4)":    "2.5000",
		"SELECT round(2::numeric, 3)":  "2.000",
		"SELECT 0::numeric(6,3)":       "0.000",
		"SELECT -0.10::numeric":        "-0.10",
		"SELECT 1.23456::numeric(4,1)": "1.2",
		"SELECT 1e3::numeric":          "1000",
		"SELECT 1.5e-3::numeric":       "0.0015",
	} {
		var got sqlext.ColumnValue[sqlext.Numeric]
		require.NoError(t, db.QueryRowContext(ctx, query).Scan(&got), query)
		assert.Equal(t, want, got.Value().String(), query)
	}

	got := sqlext.NewColumnValue(mustParseNumeric(t, "1"))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT NULL::numeric").Scan(&got))
	assert.True(t, got.IsNull())
}

// Special numeric values and columns of other types are rejected, not
// converted, and the rejection clears the destination.
func TestPostgresExactNumericRejects(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	for _, query := range []string{
		"SELECT 'NaN'::numeric",
		"SELECT 'Infinity'::numeric",
		"SELECT '-Infinity'::numeric",
		"SELECT 1.5::float8",
		"SELECT 42::int8",
	} {
		got := sqlext.NewColumnValue(mustParseNumeric(t, "1"))
		err := db.QueryRowContext(ctx, query).Scan(&got)
		require.ErrorIs(t, err, sqlext.ErrColumnType, query)
		assert.True(t, got.IsNull(), query)
	}
}
