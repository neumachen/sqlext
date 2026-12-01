//go:build integration

package postgres_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// maxDateJulianDay is the Julian day of 5874897-12-31, the last date
	// PostgreSQL 16 accepts: DATE_END_JULIAN - 1 in timestamp.h. Julian day 0
	// is the first, 4714-11-24 BC.
	maxDateJulianDay = 2147483493
	// dateNullTag tags the probe row that holds SQL NULL.
	dateNullTag = "null date"
)

// createDateProbeTable creates a table with the probe prefix that
// sqlext.OpenDisposablePostgres accepts.
func createDateProbeTable(t *testing.T, db *sql.DB) string {
	t.Helper()
	table := fmt.Sprintf("sqlext_exec_it_date_%d", time.Now().UnixNano())
	_, err := db.ExecContext(testContext(t), "CREATE TABLE "+table+" (tag text PRIMARY KEY, day date)")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), "DROP TABLE "+table)
		assert.NoError(t, err)
	})
	return table
}

// julianDay computes the Julian day of a date with the time package, apart
// from this package's own formatting and parsing. 2440588 is the Julian day
// of 1970-01-01.
func julianDay(year int, month time.Month, day int) int64 {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Unix()/(24*60*60) + 2440588
}

// insertDateProbeValues sends every probe value as the text DriverValue
// returns, through the named parameter cast @day::date, and one SQL NULL.
func insertDateProbeValues(t *testing.T, db *sql.DB, table string) {
	t.Helper()
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, day) VALUES (@tag, @day::date)")
	for _, v := range dateProbeValues {
		_, err := sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", v.name),
			sqlext.BindParameterValue("day", sqlext.NewColumnValue(mustDate(t, v.year, v.month, v.day)).DriverValue()))
		require.NoError(t, err, v.name)
	}
	_, err := sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", dateNullTag),
		sqlext.BindParameterValue("day", sqlext.ColumnValue[postgres.Date]{}.DriverValue()))
	require.NoError(t, err)
}

// queryDateTable runs query, which reads a tag and one other column, and
// returns the other column by tag as database/sql scans it into an any.
func queryDateTable(t *testing.T, db *sql.DB, query string) map[string]any {
	t.Helper()
	rows, err := sqlext.QueryContext(testContext(t), db, prepareStatement(t, query))
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	got := map[string]any{}
	for rows.Next() {
		var tag string
		var value any
		require.NoError(t, rows.Scan(&tag, &value))
		got[tag] = value
	}
	require.NoError(t, rows.Err())
	return got
}

type dateSeedRow struct {
	Tag  string
	Day  postgres.Date
	Text postgres.Date
}

// The endpoints are seeded by the server from Julian days, not from text this
// package formats, and one day beyond either endpoint is out of range on the
// server, so the range of Date is neither narrower nor wider than PostgreSQL's.
func TestPostgresDateServerRange(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)

	rows, err := sqlext.QueryContext(ctx, db, prepareStatement(t, `
		SELECT tag, day, day::text AS text FROM (VALUES
			('seeded maximum', 'J0'::date + 2147483493),
			('seeded minimum', 'J0'::date)) AS seeds (tag, day)
		ORDER BY tag`))
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		rows,
		sqlext.BindField("tag", func(r *dateSeedRow, v string) error { r.Tag = v; return nil }),
		sqlext.BindField("day", func(r *dateSeedRow, v postgres.Date) error { r.Day = v; return nil }),
		sqlext.BindField("text", func(r *dateSeedRow, v postgres.Date) error { r.Text = v; return nil }),
	)
	require.NoError(t, err)
	var got []dateSeedRow
	for rows.Next() {
		var record dateSeedRow
		require.NoError(t, scanner.Scan(&record))
		got = append(got, record)
	}
	require.NoError(t, rows.Err())
	maximum := mustDate(t, maxDateYear, time.December, 31)
	minimum := mustDate(t, minDateYear, time.November, 24)
	assert.Equal(t, []dateSeedRow{{"seeded maximum", maximum, maximum}, {"seeded minimum", minimum, minimum}}, got)
	assert.Equal(t, int64(maxDateJulianDay), julianDay(maxDateYear, time.December, 31))
	assert.Zero(t, julianDay(minDateYear, time.November, 24))

	for name, query := range map[string]string{
		"before the minimum": "SELECT 'J0'::date - 1",
		"after the maximum":  "SELECT ('J0'::date + 2147483493) + 1",
	} {
		var raw any
		err := db.QueryRowContext(ctx, query).Scan(&raw)
		var pqErr *pq.Error
		require.ErrorAs(t, err, &pqErr, name)
		assert.Equal(t, pq.ErrorCode("22008"), pqErr.Code, "%s: datetime_field_overflow", name)
	}
}

// The server stores the date DriverValue sends, checked by its Julian day,
// which PostgreSQL computes as an integer and the test computes with the time
// package. lib/pq returns a native date column as a time.Time at midnight
// with a zero offset, and NULL as nil.
func TestPostgresDateStoresArgument(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createDateProbeTable(t, db)
	insertDateProbeValues(t, db, table)

	var style string
	require.NoError(t, db.QueryRowContext(testContext(t), "SHOW DateStyle").Scan(&style))
	require.Equal(t, "ISO, MDY", style, "the tests expect the default DateStyle")

	julian := queryDateTable(t, db, "SELECT tag, day - 'J0'::date FROM "+table+" WHERE day IS NOT NULL")
	wantJulian := map[string]any{}
	for _, v := range dateProbeValues {
		wantJulian[v.name] = julianDay(v.year, v.month, v.day)
	}
	assert.Equal(t, wantJulian, julian)

	raw := queryDateTable(t, db, "SELECT tag, day FROM "+table)
	assert.Nil(t, raw[dateNullTag], "lib/pq returns NULL as nil")
	for _, v := range dateProbeValues {
		at, ok := raw[v.name].(time.Time)
		require.True(t, ok, "%s: lib/pq returns a date column as time.Time, got %T", v.name, raw[v.name])
		_, offset := at.Zone()
		assert.Zero(t, offset, v.name)
		assert.Equal(t, time.Date(v.year, v.month, v.day, 0, 0, 0, 0, time.UTC), at.UTC(), v.name)
	}
}

type dateProbeRow struct {
	Tag      string
	Day      sqlext.ColumnValue[postgres.Date]
	Plain    postgres.Date
	PlainSet bool
	Text     sqlext.ColumnValue[postgres.Date]
}

// The typed binders read a native date column, which lib/pq returns as a
// time.Time, and the ISO text of a date::text projection back into the Date
// that was sent. BindNullableField observes NULL, and BindField skips its
// setter for NULL.
func TestPostgresDateRoundTrip(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createDateProbeTable(t, db)
	insertDateProbeValues(t, db, table)

	typed, err := sqlext.QueryContext(testContext(t), db, prepareStatement(t,
		"SELECT tag, day, day AS plain, day::text AS text FROM "+table+" ORDER BY tag"))
	require.NoError(t, err)
	defer func() { require.NoError(t, typed.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		typed,
		sqlext.BindField("tag", func(r *dateProbeRow, v string) error { r.Tag = v; return nil }),
		sqlext.BindNullableField("day", func(r *dateProbeRow, v sqlext.ColumnValue[postgres.Date]) error { r.Day = v; return nil }),
		sqlext.BindField("plain", func(r *dateProbeRow, v postgres.Date) error { r.Plain = v; r.PlainSet = true; return nil }),
		sqlext.BindNullableField("text", func(r *dateProbeRow, v sqlext.ColumnValue[postgres.Date]) error { r.Text = v; return nil }),
	)
	require.NoError(t, err)
	got := map[string]dateProbeRow{}
	for typed.Next() {
		var record dateProbeRow
		require.NoError(t, scanner.Scan(&record))
		got[record.Tag] = record
	}
	require.NoError(t, typed.Err())

	want := map[string]dateProbeRow{dateNullTag: {Tag: dateNullTag}}
	for _, v := range dateProbeValues {
		d := mustDate(t, v.year, v.month, v.day)
		want[v.name] = dateProbeRow{Tag: v.name, Day: sqlext.NewColumnValue(d), Plain: d, PlainSet: true, Text: sqlext.NewColumnValue(d)}
	}
	assert.Equal(t, want, got)
	assert.True(t, got[dateNullTag].Day.IsNull(), "SQL NULL is observed as NULL")
	assert.False(t, got[dateNullTag].PlainSet, "BindField skips its setter for SQL NULL")
}

// The text DriverValue sends is ISO input, which PostgreSQL reads as the same
// date whatever the session's DateStyle. The style is changed with SET LOCAL
// inside a transaction that is rolled back, so the session keeps the default.
func TestPostgresDateArgumentIgnoresDateStyle(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	query := prepareStatement(t, "SELECT @day::date - 'J0'::date")
	for _, style := range []string{"SQL, DMY", "German", "Postgres, YMD"} {
		t.Run(style, func(t *testing.T) {
			tx, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer func() { require.NoError(t, tx.Rollback()) }()
			_, err = tx.ExecContext(ctx, "SET LOCAL DateStyle = '"+style+"'")
			require.NoError(t, err)
			for _, v := range dateProbeValues {
				var julian int64
				row, err := sqlext.QueryRowContext(ctx, tx, query,
					sqlext.BindParameterValue("day", sqlext.NewColumnValue(mustDate(t, v.year, v.month, v.day)).DriverValue()))
				require.NoError(t, err, v.name)
				require.NoError(t, row.Scan(&julian), v.name)
				assert.Equal(t, julianDay(v.year, v.month, v.day), julian, v.name)
			}
		})
	}
}

// SQL NULL and the invalid zero Date are different arguments: NULL is stored
// as NULL, while the zero Date becomes text that the ::date cast rejects, so
// nothing is stored for it.
func TestPostgresDateNullIsNotInvalidDate(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createDateProbeTable(t, db)
	ctx := testContext(t)
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, day) VALUES (@tag, @day::date)")

	_, err := sqlext.ExecContext(ctx, db, insert, sqlext.BindParameterValue("tag", dateNullTag),
		sqlext.BindParameterValue("day", sqlext.ColumnValue[postgres.Date]{}.DriverValue()))
	require.NoError(t, err)
	_, err = sqlext.ExecContext(ctx, db, insert, sqlext.BindParameterValue("tag", "invalid date"),
		sqlext.BindParameterValue("day", sqlext.NewColumnValue(postgres.Date{}).DriverValue()))
	var pqErr *pq.Error
	require.ErrorAs(t, err, &pqErr)
	assert.Equal(t, pq.ErrorCode("22007"), pqErr.Code, "invalid_datetime_format")

	stored := queryDateTable(t, db, "SELECT tag, day FROM "+table)
	assert.Equal(t, map[string]any{dateNullTag: nil}, stored)
}

// lib/pq returns the infinite dates as text, which Scan rejects.
func TestPostgresDateRejectsInfinity(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	for _, text := range []string{dateInfinityText, dateNegativeInfinityText} {
		var raw any
		require.NoError(t, db.QueryRowContext(ctx, "SELECT $1::date", text).Scan(&raw))
		assert.Equal(t, []byte(text), raw)
		value := sqlext.NewColumnValue(mustDate(t, 2024, time.February, 29))
		require.ErrorIs(t, value.Scan(raw), sqlext.ErrColumnType, text)
		assert.True(t, value.IsNull())
	}
}

// A timestamptz at midnight in the session's time zone, which lib/pq returns
// in that zone, is the date it names there, not its UTC date; any other time
// of day is rejected. The zone is changed with SET LOCAL inside a transaction
// that is rolled back.
func TestPostgresDateReadsLocalMidnight(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, tx.Rollback()) }()
	_, err = tx.ExecContext(ctx, "SET LOCAL TimeZone = 'Pacific/Kiritimati'")
	require.NoError(t, err)

	var midnight, later any
	require.NoError(t, tx.QueryRowContext(ctx,
		"SELECT '2024-02-29 00:00:00'::timestamptz, '2024-02-29 10:30:00'::timestamptz").Scan(&midnight, &later))
	at, ok := midnight.(time.Time)
	require.True(t, ok, "lib/pq returns timestamptz as time.Time, got %T", midnight)
	assert.Equal(t, time.Date(2024, time.February, 28, 10, 0, 0, 0, time.UTC), at.UTC(), "midnight at +14:00 is the day before in UTC")

	var value sqlext.ColumnValue[postgres.Date]
	require.NoError(t, value.Scan(midnight))
	assert.Equal(t, sqlext.NewColumnValue(mustDate(t, 2024, time.February, 29)), value)
	require.ErrorIs(t, value.Scan(later), sqlext.ErrColumnType)
	assert.True(t, value.IsNull())
}
