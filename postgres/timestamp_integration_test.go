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
	// maxTimestampJulianDay is the Julian day of 294276-12-31, the last date
	// of PostgreSQL 16 timestamp: TIMESTAMP_END_JULIAN - 1 in timestamp.h.
	maxTimestampJulianDay = 109203527
	// lastMicrosecondOfDay is 23:59:59.999999 in microseconds since midnight.
	lastMicrosecondOfDay = 86399999999
	// timestampNullTag tags the probe row that holds SQL NULL.
	timestampNullTag = "null timestamp"
	// timestampParts selects the Julian day and the microseconds since
	// midnight of a timestamp named x, both exact integers: EXTRACT returns
	// numeric for time since PostgreSQL 14, so no float rounding is involved.
	timestampParts = "x::date - 'J0'::date, (EXTRACT(EPOCH FROM x::time) * 1000000)::bigint"
)

// createTimestampProbeTable creates a table with the probe prefix that
// sqlext.OpenDisposablePostgres accepts.
func createTimestampProbeTable(t *testing.T, db *sql.DB) string {
	t.Helper()
	table := fmt.Sprintf("sqlext_exec_it_timestamp_%d", time.Now().UnixNano())
	_, err := db.ExecContext(testContext(t), "CREATE TABLE "+table+" (tag text PRIMARY KEY, scheduled_at timestamp)")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), "DROP TABLE "+table)
		assert.NoError(t, err)
	})
	return table
}

// insertTimestampProbeValues sends every probe value as the text DriverValue
// returns, through the named parameter cast @scheduled_at::timestamp, and one
// SQL NULL.
func insertTimestampProbeValues(t *testing.T, db *sql.DB, table string) {
	t.Helper()
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, scheduled_at) VALUES (@tag, @scheduled_at::timestamp)")
	for i, v := range timestampProbeValues {
		_, err := sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", v.name),
			sqlext.BindParameterValue(timestampColumn, sqlext.NewColumnValue(timestampProbe(t, i)).DriverValue()))
		require.NoError(t, err, v.name)
	}
	_, err := sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", timestampNullTag),
		sqlext.BindParameterValue(timestampColumn, sqlext.ColumnValue[postgres.Timestamp]{}.DriverValue()))
	require.NoError(t, err)
}

type timestampSeedRow struct {
	Tag    string
	Native postgres.Timestamp
	Text   postgres.Timestamp
	Raw    string
}

// The endpoints are seeded by the server from a Julian day plus whole
// microseconds, not from text this package formats, and one microsecond
// beyond either endpoint is out of range on the server, by arithmetic and as
// text, so the range of Timestamp is neither narrower nor wider than
// PostgreSQL's.
func TestPostgresTimestampServerRange(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	maximumSeed := fmt.Sprintf("('J0'::date + %d) + '%d microseconds'::interval", maxTimestampJulianDay, lastMicrosecondOfDay)
	minimumSeed := "'J0'::date + '0 microseconds'::interval"

	rows, err := sqlext.QueryContext(ctx, db, prepareStatement(t, `
		SELECT tag, ts AS native, ts::text AS text, ts::text AS raw FROM (VALUES
			('seeded maximum', `+maximumSeed+`),
			('seeded minimum', `+minimumSeed+`)) AS seeds (tag, ts)
		ORDER BY tag`))
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		rows,
		sqlext.BindField("tag", func(r *timestampSeedRow, v string) error { r.Tag = v; return nil }),
		sqlext.BindField("native", func(r *timestampSeedRow, v postgres.Timestamp) error { r.Native = v; return nil }),
		sqlext.BindField("text", func(r *timestampSeedRow, v postgres.Timestamp) error { r.Text = v; return nil }),
		sqlext.BindField("raw", func(r *timestampSeedRow, v string) error { r.Raw = v; return nil }),
	)
	require.NoError(t, err)
	var got []timestampSeedRow
	for rows.Next() {
		var record timestampSeedRow
		require.NoError(t, scanner.Scan(&record))
		got = append(got, record)
	}
	require.NoError(t, rows.Err())
	maximum, minimum := maxTimestamp(t), minTimestamp(t)
	assert.Equal(t, []timestampSeedRow{
		{"seeded maximum", maximum, maximum, maxTimestampText},
		{"seeded minimum", minimum, minimum, minTimestampText},
	}, got)
	assert.Equal(t, int64(maxTimestampJulianDay), julianDay(maxTimestampYear, time.December, 31))
	assert.Equal(t, int64(lastMicrosecondOfDay), probeMicroseconds(23, 59, 59, 999999))

	for name, query := range map[string]string{
		"microsecond before the seeded minimum": "SELECT 'J0'::date + '-1 microseconds'::interval",
		"microsecond after the seeded maximum":  "SELECT " + maximumSeed + " + '1 microseconds'::interval",
	} {
		var raw any
		err := db.QueryRowContext(ctx, query).Scan(&raw)
		assertTimestampOutOfRange(t, err, name)
	}
	for _, text := range []string{beforeMinTimestampText, afterMaxTimestampText} {
		var raw any
		err := db.QueryRowContext(ctx, "SELECT $1::timestamp", text).Scan(&raw)
		assertTimestampOutOfRange(t, err, text)
	}
}

func assertTimestampOutOfRange(t *testing.T, err error, name string) {
	t.Helper()
	var pqErr *pq.Error
	require.ErrorAs(t, err, &pqErr, name)
	assert.Equal(t, pq.ErrorCode("22008"), pqErr.Code, "%s: datetime_field_overflow", name)
}

// The server stores the timestamp DriverValue sends, checked by its Julian
// day and its microseconds since midnight, which PostgreSQL computes as exact
// integers and the test with the time package and plain arithmetic, and by
// the text the server prints. lib/pq returns a native timestamp column as a
// time.Time with a zero offset, and NULL as nil.
func TestPostgresTimestampStoresArgument(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createTimestampProbeTable(t, db)
	insertTimestampProbeValues(t, db, table)

	parts, err := sqlext.QueryContext(testContext(t), db, prepareStatement(t,
		"SELECT tag, "+timestampParts+" FROM (SELECT tag, scheduled_at AS x FROM "+table+" WHERE scheduled_at IS NOT NULL) AS s"))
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

	text := queryDateTable(t, db, "SELECT tag, scheduled_at::text FROM "+table+" WHERE scheduled_at IS NOT NULL")
	wantParts, wantText := map[string][2]int64{}, map[string]any{}
	for _, v := range timestampProbeValues {
		wantParts[v.name] = [2]int64{julianDay(v.year, v.month, v.day), probeMicroseconds(v.hour, v.minute, v.second, v.microsecond)}
		wantText[v.name] = v.text
	}
	assert.Equal(t, wantParts, gotParts)
	assert.Equal(t, wantText, text)

	raw := queryDateTable(t, db, "SELECT tag, scheduled_at FROM "+table)
	assert.Len(t, raw, len(timestampProbeValues)+1)
	assert.Contains(t, raw, timestampNullTag)
	assert.Nil(t, raw[timestampNullTag], "lib/pq returns NULL as nil")
	for _, v := range timestampProbeValues {
		at, ok := raw[v.name].(time.Time)
		require.True(t, ok, "%s: lib/pq returns a timestamp column as time.Time, got %T", v.name, raw[v.name])
		_, offset := at.Zone()
		assert.Zero(t, offset, v.name)
		want := time.Date(v.year, v.month, v.day, v.hour, v.minute, v.second, v.microsecond*1000, time.UTC)
		assert.True(t, want.Equal(at), "%s: got %s", v.name, at)
	}
}

type timestampProbeRow struct {
	Tag       string
	Scheduled sqlext.ColumnValue[postgres.Timestamp]
	Plain     postgres.Timestamp
	PlainSet  bool
	Text      sqlext.ColumnValue[postgres.Timestamp]
}

// The typed binders read a native timestamp column, which lib/pq returns as
// a time.Time, and the ISO text of a timestamp::text projection back into the
// Timestamp that was sent, to the microsecond and at both endpoints.
// BindNullableField observes NULL, and BindField skips its setter for NULL.
func TestPostgresTimestampRoundTrip(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createTimestampProbeTable(t, db)
	insertTimestampProbeValues(t, db, table)

	typed, err := sqlext.QueryContext(testContext(t), db, prepareStatement(t,
		"SELECT tag, scheduled_at, scheduled_at AS plain, scheduled_at::text AS text FROM "+table+" ORDER BY tag"))
	require.NoError(t, err)
	defer func() { require.NoError(t, typed.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		typed,
		sqlext.BindField("tag", func(r *timestampProbeRow, v string) error { r.Tag = v; return nil }),
		sqlext.BindNullableField(timestampColumn, func(r *timestampProbeRow, v sqlext.ColumnValue[postgres.Timestamp]) error {
			r.Scheduled = v
			return nil
		}),
		sqlext.BindField("plain", func(r *timestampProbeRow, v postgres.Timestamp) error { r.Plain = v; r.PlainSet = true; return nil }),
		sqlext.BindNullableField("text", func(r *timestampProbeRow, v sqlext.ColumnValue[postgres.Timestamp]) error { r.Text = v; return nil }),
	)
	require.NoError(t, err)
	got := map[string]timestampProbeRow{}
	for typed.Next() {
		var record timestampProbeRow
		require.NoError(t, scanner.Scan(&record))
		got[record.Tag] = record
	}
	require.NoError(t, typed.Err())

	want := map[string]timestampProbeRow{timestampNullTag: {Tag: timestampNullTag}}
	for i, v := range timestampProbeValues {
		sent := timestampProbe(t, i)
		want[v.name] = timestampProbeRow{
			Tag: v.name, Scheduled: sqlext.NewColumnValue(sent), Plain: sent, PlainSet: true, Text: sqlext.NewColumnValue(sent),
		}
	}
	assert.Equal(t, want, got)
	assert.True(t, got[timestampNullTag].Scheduled.IsNull(), "SQL NULL is observed as NULL")
	assert.True(t, got[timestampNullTag].Text.IsNull(), "SQL NULL is observed as NULL through timestamp::text")
	assert.False(t, got[timestampNullTag].PlainSet, "BindField skips its setter for SQL NULL")
}

// The text DriverValue sends is ISO input, which PostgreSQL reads as the same
// timestamp whatever the session's DateStyle. The style is changed with SET
// LOCAL inside a transaction that is rolled back, so the session keeps the
// default.
func TestPostgresTimestampArgumentIgnoresDateStyle(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	query := prepareStatement(t, "SELECT "+timestampParts+" FROM (SELECT @scheduled_at::timestamp AS x) AS s")
	for _, style := range []string{"SQL, DMY", "German", "Postgres, YMD"} {
		t.Run(style, func(t *testing.T) {
			tx, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer func() { require.NoError(t, tx.Rollback()) }()
			_, err = tx.ExecContext(ctx, "SET LOCAL DateStyle = '"+style+"'")
			require.NoError(t, err)
			for i, v := range timestampProbeValues {
				var julian, micros int64
				row, err := sqlext.QueryRowContext(ctx, tx, query,
					sqlext.BindParameterValue(timestampColumn, sqlext.NewColumnValue(timestampProbe(t, i)).DriverValue()))
				require.NoError(t, err, v.name)
				require.NoError(t, row.Scan(&julian, &micros), v.name)
				assert.Equal(t, julianDay(v.year, v.month, v.day), julian, v.name)
				assert.Equal(t, probeMicroseconds(v.hour, v.minute, v.second, v.microsecond), micros, v.name)
			}
		})
	}
}

// SQL NULL and the invalid zero Timestamp are different arguments: NULL is
// stored as NULL, while the zero Timestamp becomes text that the ::timestamp
// cast rejects, so nothing is stored for it.
func TestPostgresTimestampNullIsNotInvalidTimestamp(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createTimestampProbeTable(t, db)
	ctx := testContext(t)
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, scheduled_at) VALUES (@tag, @scheduled_at::timestamp)")

	_, err := sqlext.ExecContext(ctx, db, insert, sqlext.BindParameterValue("tag", timestampNullTag),
		sqlext.BindParameterValue(timestampColumn, sqlext.ColumnValue[postgres.Timestamp]{}.DriverValue()))
	require.NoError(t, err)
	_, err = sqlext.ExecContext(ctx, db, insert, sqlext.BindParameterValue("tag", "invalid timestamp"),
		sqlext.BindParameterValue(timestampColumn, sqlext.NewColumnValue(postgres.Timestamp{}).DriverValue()))
	var pqErr *pq.Error
	require.ErrorAs(t, err, &pqErr)
	assert.Equal(t, pq.ErrorCode("22007"), pqErr.Code, "invalid_datetime_format")

	stored := queryDateTable(t, db, "SELECT tag, scheduled_at FROM "+table)
	assert.Equal(t, map[string]any{timestampNullTag: nil}, stored)
}

// lib/pq returns the infinite timestamps as text, which Scan rejects.
func TestPostgresTimestampRejectsInfinity(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	for _, text := range []string{dateInfinityText, dateNegativeInfinityText} {
		var raw any
		require.NoError(t, db.QueryRowContext(ctx, "SELECT $1::timestamp", text).Scan(&raw))
		assert.Equal(t, []byte(text), raw)
		value := sqlext.NewColumnValue(maxTimestamp(t))
		require.ErrorIs(t, value.Scan(raw), sqlext.ErrColumnType, text)
		assert.True(t, value.IsNull())
	}
}

// Scan infers nothing from a timestamptz column: lib/pq delivers it in the
// session's TimeZone and Scan reads that wall clock, while AT TIME ZONE
// chooses the zone in the query. timestamptz text carries an offset and is
// rejected. The zone is changed with SET LOCAL inside a transaction that is
// rolled back.
func TestPostgresTimestampReadsTimestamptzWallClock(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, tx.Rollback()) }()
	_, err = tx.ExecContext(ctx, "SET LOCAL TimeZone = 'Pacific/Kiritimati'")
	require.NoError(t, err)

	var session, utc, text any
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT x, x AT TIME ZONE 'UTC', x::text
		FROM (SELECT '2024-02-28 11:02:03.000004+00'::timestamptz AS x) AS s`).Scan(&session, &utc, &text))

	leap := mustDate(t, 2024, time.February, 29)
	var value sqlext.ColumnValue[postgres.Timestamp]
	require.NoError(t, value.Scan(session))
	assert.Equal(t, sqlext.NewColumnValue(mustTimestamp(t, leap, mustTime(t, 1, 2, 3, 4))), value, "the wall clock at +14:00")
	require.NoError(t, value.Scan(utc))
	assert.Equal(t, sqlext.NewColumnValue(mustTimestamp(t, mustDate(t, 2024, time.February, 28), mustTime(t, 11, 2, 3, 4))), value)
	require.ErrorIs(t, value.Scan(text), sqlext.ErrColumnType)
	assert.True(t, value.IsNull())
}
