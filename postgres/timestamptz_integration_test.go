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
	// timestampTZNullTag tags the probe row that holds SQL NULL.
	timestampTZNullTag = "null timestamptz"
	// rawClockLayout prints the wall clock and numeric offset of the
	// time.Time lib/pq returns.
	rawClockLayout = "2006-01-02 15:04:05.000000 -07:00"
	// castTimestampTZQuery reads its parameter as timestamptz input.
	castTimestampTZQuery = "SELECT $1::timestamptz"
)

// timestampTZSessions are session TimeZones with distinct offsets for the
// first probe instant, 2024-02-29 12:34:56.123456 UTC, which none of them
// observes daylight saving time at. Each lists the wall clock and offset
// lib/pq returns there and the text the server prints.
var timestampTZSessions = []struct {
	zone, raw, text string
}{
	{"UTC", "2024-02-29 12:34:56.123456 +00:00", "2024-02-29 12:34:56.123456+00"},
	{"Pacific/Kiritimati", "2024-03-01 02:34:56.123456 +14:00", "2024-03-01 02:34:56.123456+14"},
	{"America/St_Johns", "2024-02-29 09:04:56.123456 -03:30", "2024-02-29 09:04:56.123456-03:30"},
	{"Asia/Kathmandu", "2024-02-29 18:19:56.123456 +05:45", "2024-02-29 18:19:56.123456+05:45"},
}

// createTimestampTZProbeTable creates a table with the probe prefix that
// sqlext.OpenDisposablePostgres accepts.
func createTimestampTZProbeTable(t *testing.T, db *sql.DB) string {
	t.Helper()
	table := fmt.Sprintf("sqlext_exec_it_timestamptz_%d", time.Now().UnixNano())
	_, err := db.ExecContext(testContext(t), "CREATE TABLE "+table+" (tag text PRIMARY KEY, received_at timestamptz)")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), "DROP TABLE "+table)
		assert.NoError(t, err)
	})
	return table
}

// insertTimestampTZProbeValues sends every probe value as the text
// DriverValue returns, through the named parameter cast
// @received_at::timestamptz, and one SQL NULL.
func insertTimestampTZProbeValues(t *testing.T, db *sql.DB, table string) {
	t.Helper()
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, received_at) VALUES (@tag, @received_at::timestamptz)")
	for i, v := range timestampTZProbeValues {
		_, err := sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", v.name),
			sqlext.BindParameterValue(timestampTZColumn, sqlext.NewColumnValue(timestampTZProbe(t, i)).DriverValue()))
		require.NoError(t, err, v.name)
	}
	_, err := sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", timestampTZNullTag),
		sqlext.BindParameterValue(timestampTZColumn, sqlext.ColumnValue[postgres.TimestampTZ]{}.DriverValue()))
	require.NoError(t, err)
}

// wantTimestampTZParts computes the Julian day and microseconds since
// midnight of each probe from its UTC fields, with the time package and plain
// arithmetic, apart from this package's own conversions.
func wantTimestampTZParts(i int) [2]int64 {
	v := timestampTZProbeValues[i]
	return [2]int64{julianDay(v.year, v.month, v.day), probeMicroseconds(v.hour, v.minute, v.second, v.microsecond)}
}

// beginTimestampTZSession starts a transaction that is rolled back at the end
// of the test, with the session TimeZone set for it alone, and checks that the
// server reports that zone.
func beginTimestampTZSession(t *testing.T, db *sql.DB, zone string) *sql.Tx {
	t.Helper()
	ctx := testContext(t)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, tx.Rollback()) })
	_, err = tx.ExecContext(ctx, "SELECT set_config('TimeZone', $1, true)", zone)
	require.NoError(t, err)
	var current string
	require.NoError(t, tx.QueryRowContext(ctx, "SELECT current_setting('TimeZone')").Scan(&current))
	require.Equal(t, zone, current)
	return tx
}

type timestampTZSeedRow struct {
	Tag    string
	Native postgres.TimestampTZ
	Raw    string
}

// The UTC endpoints are seeded by the server from a Julian day plus whole
// microseconds, not from text this package formats, and equal the text
// DriverValue sends for them. One microsecond beyond either endpoint is out
// of range on the server, by arithmetic and as text, and so is an endpoint
// wall clock at an offset that moves it outside, while an outside wall clock
// at an offset that moves it inside is in range: the server judges the range
// in UTC, as NewTimestampTZ does.
func TestPostgresTimestampTZServerRange(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	tx := beginTimestampTZSession(t, db, "UTC")
	maximumSeed := fmt.Sprintf("(('J0'::date + %d) + '%d microseconds'::interval) AT TIME ZONE 'UTC'",
		maxTimestampJulianDay, lastMicrosecondOfDay)
	minimumSeed := "('J0'::date + '0 microseconds'::interval) AT TIME ZONE 'UTC'"

	rows, err := sqlext.QueryContext(ctx, tx, prepareStatement(t, `
		SELECT tag, ts AS native, ts::text AS raw FROM (VALUES
			('server maximum', `+maximumSeed+`),
			('server minimum', `+minimumSeed+`)) AS seeds (tag, ts)
		ORDER BY tag`))
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		rows,
		sqlext.BindField("tag", func(r *timestampTZSeedRow, v string) error { r.Tag = v; return nil }),
		sqlext.BindField("native", func(r *timestampTZSeedRow, v postgres.TimestampTZ) error { r.Native = v; return nil }),
		sqlext.BindField("raw", func(r *timestampTZSeedRow, v string) error { r.Raw = v; return nil }),
	)
	require.NoError(t, err)
	var got []timestampTZSeedRow
	for rows.Next() {
		var record timestampTZSeedRow
		require.NoError(t, scanner.Scan(&record))
		got = append(got, record)
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, []timestampTZSeedRow{
		{"server maximum", maxTimestampTZ(t), "294276-12-31 23:59:59.999999+00"},
		{"server minimum", minTimestampTZ(t), "4714-11-24 00:00:00+00 BC"},
	}, got)

	for _, endpoint := range []struct{ seed, text string }{
		{maximumSeed, maxTimestampTZText},
		{minimumSeed, minTimestampTZText},
		{maximumSeed, "294277-01-01 00:59:59.999999+01:00"},
		{minimumSeed, "4714-11-23 23:00:00-01:00 BC"},
	} {
		var same bool
		require.NoError(t, tx.QueryRowContext(ctx, "SELECT "+endpoint.seed+" = $1::timestamptz", endpoint.text).Scan(&same), endpoint.text)
		assert.True(t, same, endpoint.text)
	}
	assertTimestampTZOutOfRange(t, tx, maximumSeed, minimumSeed)
}

func assertTimestampTZOutOfRange(t *testing.T, tx *sql.Tx, maximumSeed, minimumSeed string) {
	t.Helper()
	ctx := testContext(t)
	// An error aborts the transaction, so each query runs in a savepoint.
	for _, probe := range []struct{ query, text string }{
		{"SELECT " + minimumSeed + " - '1 microseconds'::interval", ""},
		{"SELECT " + maximumSeed + " + '1 microseconds'::interval", ""},
		{castTimestampTZQuery, "4714-11-23 23:59:59.999999+00:00 BC"},
		{castTimestampTZQuery, "294277-01-01 00:00:00+00:00"},
		{castTimestampTZQuery, "4714-11-24 00:00:00+01:00 BC"},
		{castTimestampTZQuery, "294276-12-31 23:59:59.999999-01:00"},
	} {
		_, err := tx.ExecContext(ctx, "SAVEPOINT out_of_range")
		require.NoError(t, err)
		var args []any
		if probe.text != "" {
			args = append(args, probe.text)
		}
		var raw any
		err = tx.QueryRowContext(ctx, probe.query, args...).Scan(&raw)
		assertTimestampOutOfRange(t, err, probe.query+" "+probe.text)
		_, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT out_of_range")
		require.NoError(t, err)
	}
}

// The server stores the instant DriverValue sends, checked by the Julian day
// and microseconds since midnight of its UTC wall clock, which PostgreSQL
// computes as exact integers. lib/pq returns the native column as a
// time.Time at that instant, and NULL as nil.
func TestPostgresTimestampTZStoresArgument(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createTimestampTZProbeTable(t, db)
	insertTimestampTZProbeValues(t, db, table)

	parts, err := sqlext.QueryContext(testContext(t), db, prepareStatement(t,
		"SELECT tag, "+timestampParts+" FROM (SELECT tag, received_at AT TIME ZONE 'UTC' AS x FROM "+table+
			" WHERE received_at IS NOT NULL) AS s"))
	require.NoError(t, err)
	defer func() { require.NoError(t, parts.Close()) }()
	gotParts := map[string][2]int64{}
	for parts.Next() {
		var tag string
		var julian, micros int64
		require.NoError(t, parts.Scan(&tag, &julian, &micros))
		gotParts[tag] = [2]int64{julian, micros}
	}
	require.NoError(t, parts.Err())
	wantParts := map[string][2]int64{}
	for i, v := range timestampTZProbeValues {
		wantParts[v.name] = wantTimestampTZParts(i)
	}
	assert.Equal(t, wantParts, gotParts)

	raw := queryDateTable(t, db, "SELECT tag, received_at FROM "+table)
	assert.Len(t, raw, len(timestampTZProbeValues)+1)
	assert.Contains(t, raw, timestampTZNullTag)
	assert.Nil(t, raw[timestampTZNullTag], "lib/pq returns NULL as nil")
	for i, v := range timestampTZProbeValues {
		at, ok := raw[v.name].(time.Time)
		require.True(t, ok, "%s: lib/pq returns a timestamptz column as time.Time, got %T", v.name, raw[v.name])
		assert.True(t, timestampTZProbeTime(i).Equal(at), "%s: got %s", v.name, at)
	}
}

type timestampTZProbeRow struct {
	Tag      string
	Received sqlext.ColumnValue[postgres.TimestampTZ]
	Plain    postgres.TimestampTZ
	PlainSet bool
}

// The same stored instants are read in sessions with distinct TimeZones.
// lib/pq returns each in the session's zone, with a different wall clock and
// offset, and the server prints it there; the typed RowScanner reads the same
// TimestampTZ that was sent in every session, to the microsecond and at both
// endpoints. BindNullableField observes NULL, and BindField skips its setter
// for NULL.
func TestPostgresTimestampTZSessionTimeZones(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createTimestampTZProbeTable(t, db)
	insertTimestampTZProbeValues(t, db, table)
	want := map[string]timestampTZProbeRow{timestampTZNullTag: {Tag: timestampTZNullTag}}
	for i, v := range timestampTZProbeValues {
		sent := timestampTZProbe(t, i)
		want[v.name] = timestampTZProbeRow{Tag: v.name, Received: sqlext.NewColumnValue(sent), Plain: sent, PlainSet: true}
	}
	for _, session := range timestampTZSessions {
		t.Run(session.zone, func(t *testing.T) {
			tx := beginTimestampTZSession(t, db, session.zone)
			var raw any
			var text string
			require.NoError(t, tx.QueryRowContext(testContext(t),
				"SELECT received_at, received_at::text FROM "+table+" WHERE tag = $1", timestampTZProbeValues[0].name).Scan(&raw, &text))
			at, ok := raw.(time.Time)
			require.True(t, ok, "lib/pq returns a timestamptz column as time.Time, got %T", raw)
			assert.Equal(t, session.raw, at.Format(rawClockLayout), "lib/pq clock and offset in the session's zone")
			assert.Equal(t, session.text, text, "the server prints the instant in the session's zone")
			var value sqlext.ColumnValue[postgres.TimestampTZ]
			require.NoError(t, value.Scan(raw))
			assert.Equal(t, sqlext.NewColumnValue(timestampTZProbe(t, 0)), value)

			got := scanTimestampTZTable(t, tx, table)
			assert.Equal(t, want, got)
			assert.True(t, got[timestampTZNullTag].Received.IsNull(), "SQL NULL is observed as NULL")
			assert.False(t, got[timestampTZNullTag].PlainSet, "BindField skips its setter for SQL NULL")
		})
	}
}

func scanTimestampTZTable(t *testing.T, tx *sql.Tx, table string) map[string]timestampTZProbeRow {
	t.Helper()
	rows, err := sqlext.QueryContext(testContext(t), tx, prepareStatement(t,
		"SELECT tag, received_at, received_at AS plain FROM "+table+" ORDER BY tag"))
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		rows,
		sqlext.BindField("tag", func(r *timestampTZProbeRow, v string) error { r.Tag = v; return nil }),
		sqlext.BindNullableField(timestampTZColumn, func(r *timestampTZProbeRow, v sqlext.ColumnValue[postgres.TimestampTZ]) error {
			r.Received = v
			return nil
		}),
		sqlext.BindField("plain", func(r *timestampTZProbeRow, v postgres.TimestampTZ) error { r.Plain = v; r.PlainSet = true; return nil }),
	)
	require.NoError(t, err)
	got := map[string]timestampTZProbeRow{}
	for rows.Next() {
		var record timestampTZProbeRow
		require.NoError(t, scanner.Scan(&record))
		got[record.Tag] = record
	}
	require.NoError(t, rows.Err())
	return got
}

// The text DriverValue sends carries an explicit +00:00 in the ISO form, so
// the server reads the same instant whatever the session's TimeZone and
// DateStyle.
func TestPostgresTimestampTZArgumentIgnoresSessionSettings(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	query := prepareStatement(t, "SELECT "+timestampParts+
		" FROM (SELECT @received_at::timestamptz AT TIME ZONE 'UTC' AS x) AS s")
	styles := []string{"ISO, MDY", "SQL, MDY", "German, DMY", "Postgres, DMY"}
	for n, session := range timestampTZSessions {
		style := styles[n%len(styles)]
		t.Run(session.zone+" "+style, func(t *testing.T) {
			tx := beginTimestampTZSession(t, db, session.zone)
			_, err := tx.ExecContext(ctx, "SELECT set_config('DateStyle', $1, true)", style)
			require.NoError(t, err)
			for i, v := range timestampTZProbeValues {
				var julian, micros int64
				row, err := sqlext.QueryRowContext(ctx, tx, query,
					sqlext.BindParameterValue(timestampTZColumn, sqlext.NewColumnValue(timestampTZProbe(t, i)).DriverValue()))
				require.NoError(t, err, v.name)
				require.NoError(t, row.Scan(&julian, &micros), v.name)
				assert.Equal(t, wantTimestampTZParts(i), [2]int64{julian, micros}, v.name)
			}
		})
	}
}

// SQL NULL and the invalid zero TimestampTZ are different arguments: NULL is
// stored as NULL, while the zero TimestampTZ becomes text that the
// ::timestamptz cast rejects, so nothing is stored for it.
func TestPostgresTimestampTZNullIsNotInvalidTimestampTZ(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createTimestampTZProbeTable(t, db)
	ctx := testContext(t)
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, received_at) VALUES (@tag, @received_at::timestamptz)")

	_, err := sqlext.ExecContext(ctx, db, insert, sqlext.BindParameterValue("tag", timestampTZNullTag),
		sqlext.BindParameterValue(timestampTZColumn, sqlext.ColumnValue[postgres.TimestampTZ]{}.DriverValue()))
	require.NoError(t, err)
	_, err = sqlext.ExecContext(ctx, db, insert, sqlext.BindParameterValue("tag", "invalid timestamptz"),
		sqlext.BindParameterValue(timestampTZColumn, sqlext.NewColumnValue(postgres.TimestampTZ{}).DriverValue()))
	var pqErr *pq.Error
	require.ErrorAs(t, err, &pqErr)
	assert.Equal(t, pq.ErrorCode("22007"), pqErr.Code, "invalid_datetime_format")

	stored := queryDateTable(t, db, "SELECT tag, received_at FROM "+table)
	assert.Equal(t, map[string]any{timestampTZNullTag: nil}, stored)
}

// lib/pq returns the infinite timestamptz values as text, and a
// timestamptz::text projection is text too; Scan parses neither. A timestamp
// column also arrives as a time.Time, with a zero offset whatever the
// session's TimeZone, and Scan reads that wall clock as UTC: time.Time does
// not record the SQL type.
func TestPostgresTimestampTZRejectsTextAndReadsTimestampAsUTC(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	tx := beginTimestampTZSession(t, db, "Pacific/Kiritimati")
	for _, text := range []string{dateInfinityText, dateNegativeInfinityText} {
		var raw any
		require.NoError(t, tx.QueryRowContext(ctx, castTimestampTZQuery, text).Scan(&raw))
		assert.Equal(t, []byte(text), raw)
		value := sqlext.NewColumnValue(maxTimestampTZ(t))
		require.ErrorIs(t, value.Scan(raw), sqlext.ErrColumnType, text)
		assert.True(t, value.IsNull())
	}

	var text, wall any
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT $1::timestamptz::text, $1::timestamptz AT TIME ZONE 'UTC'`,
		timestampTZProbeValues[0].text).Scan(&text, &wall))
	assert.Equal(t, timestampTZSessions[1].text, text)
	var value sqlext.ColumnValue[postgres.TimestampTZ]
	require.ErrorIs(t, value.Scan(text), sqlext.ErrColumnType)
	assert.True(t, value.IsNull())
	require.NoError(t, value.Scan(wall))
	assert.Equal(t, sqlext.NewColumnValue(timestampTZProbe(t, 0)), value)
}
