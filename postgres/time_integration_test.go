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

// timeNullTag tags the probe row that holds SQL NULL.
const timeNullTag = "null time"

// createTimeProbeTable creates a table with the probe prefix that
// sqlext.OpenDisposablePostgres accepts.
func createTimeProbeTable(t *testing.T, db *sql.DB) string {
	t.Helper()
	table := fmt.Sprintf("sqlext_exec_it_time_%d", time.Now().UnixNano())
	_, err := db.ExecContext(testContext(t), "CREATE TABLE "+table+" (tag text PRIMARY KEY, clock time)")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), "DROP TABLE "+table)
		assert.NoError(t, err)
	})
	return table
}

// probeMicroseconds computes the microseconds since midnight of a probe value
// with plain arithmetic, apart from this package's own conversions.
func probeMicroseconds(hour, minute, second, microsecond int) int64 {
	return ((int64(hour)*60+int64(minute))*60+int64(second))*1000000 + int64(microsecond)
}

// insertTimeProbeValues sends every probe value as the text DriverValue
// returns, through the named parameter cast @clock::time, and one SQL NULL.
func insertTimeProbeValues(t *testing.T, db *sql.DB, table string) {
	t.Helper()
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, clock) VALUES (@tag, @clock::time)")
	for _, v := range timeProbeValues {
		_, err := sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", v.name),
			sqlext.BindParameterValue("clock", sqlext.NewColumnValue(mustTime(t, v.hour, v.minute, v.second, v.microsecond)).DriverValue()))
		require.NoError(t, err, v.name)
	}
	_, err := sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", timeNullTag),
		sqlext.BindParameterValue("clock", sqlext.ColumnValue[postgres.Time]{}.DriverValue()))
	require.NoError(t, err)
}

type timeSeedRow struct {
	Tag  string
	Text postgres.Time
}

// The endpoints are produced by the server with make_time, not from text this
// package formats, and one microsecond beyond 24:00:00 is out of range on the
// server, so the range of Time is neither narrower nor wider than
// PostgreSQL's.
func TestPostgresTimeServerRange(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)

	rows, err := sqlext.QueryContext(ctx, db, prepareStatement(t, `
		SELECT tag, clock::text AS text FROM (VALUES
			('a seeded start of day', make_time(0, 0, 0)),
			('b seeded last microsecond', make_time(23, 59, 59.999999)),
			('c seeded end of day', make_time(24, 0, 0))) AS seeds (tag, clock)
		ORDER BY tag`))
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		rows,
		sqlext.BindField("tag", func(r *timeSeedRow, v string) error { r.Tag = v; return nil }),
		sqlext.BindField("text", func(r *timeSeedRow, v postgres.Time) error { r.Text = v; return nil }),
	)
	require.NoError(t, err)
	var got []timeSeedRow
	for rows.Next() {
		var record timeSeedRow
		require.NoError(t, scanner.Scan(&record))
		got = append(got, record)
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, []timeSeedRow{
		{"a seeded start of day", postgres.Time{}},
		{"b seeded last microsecond", mustTime(t, 23, 59, 59, 999999)},
		{"c seeded end of day", mustTime(t, endOfDayHour, 0, 0, 0)},
	}, got)

	for name, query := range map[string]string{
		"make_time one microsecond past 24:00": "SELECT make_time(24, 0, 0.000001)",
		"text one microsecond past 24:00":      "SELECT '24:00:00.000001'::time",
	} {
		var raw any
		err := db.QueryRowContext(ctx, query).Scan(&raw)
		var pqErr *pq.Error
		require.ErrorAs(t, err, &pqErr, name)
		assert.Equal(t, pq.ErrorCode("22008"), pqErr.Code, "%s: datetime_field_overflow", name)
	}
}

// The server stores the time DriverValue sends, checked by its microseconds
// since midnight, which PostgreSQL computes exactly as numeric and the test
// computes with plain arithmetic, and by the text the server prints. lib/pq
// returns a native time column as a time.Time on January 1 of year 0 in UTC,
// except 24:00:00, which it returns as midnight of January 2, and NULL as nil.
func TestPostgresTimeStoresArgument(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createTimeProbeTable(t, db)
	insertTimeProbeValues(t, db, table)

	micros := queryDateTable(t, db, "SELECT tag, (EXTRACT(EPOCH FROM clock) * 1000000)::bigint FROM "+table+" WHERE clock IS NOT NULL")
	text := queryDateTable(t, db, "SELECT tag, clock::text FROM "+table+" WHERE clock IS NOT NULL")
	wantMicros, wantText := map[string]any{}, map[string]any{}
	for _, v := range timeProbeValues {
		wantMicros[v.name] = probeMicroseconds(v.hour, v.minute, v.second, v.microsecond)
		wantText[v.name] = v.text
	}
	assert.Equal(t, wantMicros, micros)
	assert.Equal(t, wantText, text)

	raw := queryDateTable(t, db, "SELECT tag, clock FROM "+table)
	assert.Len(t, raw, len(timeProbeValues)+1)
	assert.Contains(t, raw, timeNullTag)
	assert.Nil(t, raw[timeNullTag], "lib/pq returns NULL as nil")
	for _, v := range timeProbeValues {
		at, ok := raw[v.name].(time.Time)
		require.True(t, ok, "%s: lib/pq returns a time column as time.Time, got %T", v.name, raw[v.name])
		want := time.Date(0, time.January, 1, v.hour, v.minute, v.second, v.microsecond*1000, time.UTC)
		if v.hour == endOfDayHour {
			want = time.Date(0, time.January, 2, 0, 0, 0, 0, time.UTC)
		}
		assert.Equal(t, time.UTC, at.Location(), v.name)
		assert.True(t, want.Equal(at), "%s: got %s", v.name, at)
	}
}

type timeProbeRow struct {
	Tag      string
	Clock    sqlext.ColumnValue[postgres.Time]
	Plain    postgres.Time
	PlainSet bool
	Text     sqlext.ColumnValue[postgres.Time]
}

// The typed binders read a native time column, which lib/pq returns as a
// time.Time, and the time::text projection back into the Time that was sent,
// for every probe value but 24:00:00, whose native encoding Scan rejects; see
// TestPostgresTimeNativeEndOfDay. BindNullableField observes NULL, and
// BindField skips its setter for NULL, while midnight is present.
func TestPostgresTimeRoundTrip(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createTimeProbeTable(t, db)
	insertTimeProbeValues(t, db, table)

	typed, err := sqlext.QueryContext(testContext(t), db, prepareStatement(t,
		"SELECT tag, clock, clock AS plain, clock::text AS text FROM "+table+
			" WHERE clock IS DISTINCT FROM '24:00:00'::time ORDER BY tag"))
	require.NoError(t, err)
	defer func() { require.NoError(t, typed.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		typed,
		sqlext.BindField("tag", func(r *timeProbeRow, v string) error { r.Tag = v; return nil }),
		sqlext.BindNullableField("clock", func(r *timeProbeRow, v sqlext.ColumnValue[postgres.Time]) error { r.Clock = v; return nil }),
		sqlext.BindField("plain", func(r *timeProbeRow, v postgres.Time) error { r.Plain = v; r.PlainSet = true; return nil }),
		sqlext.BindNullableField("text", func(r *timeProbeRow, v sqlext.ColumnValue[postgres.Time]) error { r.Text = v; return nil }),
	)
	require.NoError(t, err)
	got := map[string]timeProbeRow{}
	for typed.Next() {
		var record timeProbeRow
		require.NoError(t, scanner.Scan(&record))
		got[record.Tag] = record
	}
	require.NoError(t, typed.Err())

	want := map[string]timeProbeRow{timeNullTag: {Tag: timeNullTag}}
	for _, v := range timeProbeValues {
		if v.hour == endOfDayHour {
			continue
		}
		sent := mustTime(t, v.hour, v.minute, v.second, v.microsecond)
		want[v.name] = timeProbeRow{
			Tag: v.name, Clock: sqlext.NewColumnValue(sent), Plain: sent, PlainSet: true, Text: sqlext.NewColumnValue(sent),
		}
	}
	assert.Equal(t, want, got)
	assert.True(t, got[timeNullTag].Clock.IsNull(), "SQL NULL is observed as NULL")
	assert.True(t, got[timeNullTag].Text.IsNull(), "SQL NULL is observed as NULL through time::text")
	assert.False(t, got[timeNullTag].PlainSet, "BindField skips its setter for SQL NULL")
	startOfDay := timeProbeValues[0]
	require.Equal(t, timeStartOfDayText, startOfDay.text)
	assert.False(t, got[startOfDay.name].Clock.IsNull(), "midnight is a value, not NULL")
}

// scanTimeByTag reads expression, aliased as clock, from the probe row with
// tag through a nullable typed binding. It reports the value the setter
// received, whether the setter ran, and the error of the scan.
func scanTimeByTag(t *testing.T, db *sql.DB, table, expression, tag string) (sqlext.ColumnValue[postgres.Time], bool, error) {
	t.Helper()
	rows, err := sqlext.QueryContext(testContext(t), db,
		prepareStatement(t, "SELECT "+expression+" AS clock FROM "+table+" WHERE tag = @tag"), sqlext.BindParameterValue("tag", tag))
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	var got sqlext.ColumnValue[postgres.Time]
	called := false
	scanner, err := sqlext.NewRowScanner(rows,
		sqlext.BindNullableField("clock", func(_ *timeProbeRow, v sqlext.ColumnValue[postgres.Time]) error { got = v; called = true; return nil }))
	require.NoError(t, err)
	require.True(t, rows.Next(), tag)
	scanErr := scanner.Scan(&timeProbeRow{})
	require.False(t, rows.Next(), tag)
	require.NoError(t, rows.Err())
	return got, called, scanErr
}

// lib/pq decodes a native 24:00:00 as midnight of January 2, year 0, which
// Scan rejects with an error pointing to time::text instead of reading it as
// midnight, the start of a day; the setter does not run. The time::text
// projection reads the end of the day exactly, and it stays distinct from
// midnight and from SQL NULL, natively and as text.
func TestPostgresTimeNativeEndOfDay(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createTimeProbeTable(t, db)
	insertTimeProbeValues(t, db, table)
	startOfDay, endOfDay := timeProbeValues[0], timeProbeValues[len(timeProbeValues)-1]
	require.Equal(t, timeStartOfDayText, startOfDay.text)
	require.Equal(t, timeEndOfDayText, endOfDay.text)

	_, called, err := scanTimeByTag(t, db, table, "clock", endOfDay.name)
	require.ErrorIs(t, err, sqlext.ErrColumnType)
	assert.Contains(t, err.Error(), `column "clock"`)
	assert.Contains(t, err.Error(), "time::text")
	assert.False(t, called, "a rejected column skips its setter")

	text, called, err := scanTimeByTag(t, db, table, "clock::text", endOfDay.name)
	require.NoError(t, err)
	assert.True(t, called)
	assert.Equal(t, sqlext.NewColumnValue(mustTime(t, endOfDayHour, 0, 0, 0)), text)

	for _, expression := range []string{"clock", "clock::text"} {
		midnight, _, err := scanTimeByTag(t, db, table, expression, startOfDay.name)
		require.NoError(t, err, expression)
		assert.Equal(t, sqlext.NewColumnValue(postgres.Time{}), midnight, expression)
		null, called, err := scanTimeByTag(t, db, table, expression, timeNullTag)
		require.NoError(t, err, expression)
		assert.True(t, called, "%s: the nullable binding observes NULL", expression)
		assert.True(t, null.IsNull(), expression)
		assert.NotEqual(t, text, midnight, "%s: the end of the day is not midnight", expression)
		assert.NotEqual(t, text, null, "%s: the end of the day is not NULL", expression)
	}
}

// A timestamp at the start of January 2, 1 BC, which lib/pq returns as the
// same time.Time as a native 24:00:00, cannot be told apart from that
// encoding and is rejected too. Projecting it to the SQL type time in the
// query, natively or as text, reads its clock, midnight.
func TestPostgresTimeReservedTimestamp(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	const reserved = "'0001-01-02 00:00:00 BC'::timestamp"
	var raw any
	require.NoError(t, db.QueryRowContext(ctx, "SELECT "+reserved).Scan(&raw))
	at, ok := raw.(time.Time)
	require.True(t, ok, "lib/pq returns timestamp as time.Time, got %T", raw)
	assert.True(t, time.Date(0, time.January, 2, 0, 0, 0, 0, time.UTC).Equal(at), "got %s", at)
	_, offset := at.Zone()
	assert.Zero(t, offset)

	var value sqlext.ColumnValue[postgres.Time]
	require.ErrorIs(t, value.Scan(raw), sqlext.ErrColumnType)
	assert.True(t, value.IsNull())

	for _, projection := range []string{reserved + "::time", reserved + "::time::text"} {
		var projected any
		require.NoError(t, db.QueryRowContext(ctx, "SELECT "+projection).Scan(&projected), projection)
		require.NoError(t, value.Scan(projected), projection)
		assert.Equal(t, sqlext.NewColumnValue(postgres.Time{}), value, projection)
	}
}
