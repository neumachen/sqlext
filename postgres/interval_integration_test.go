//go:build integration

package postgres_test

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// createIntervalProbeTable creates a table with the probe prefix that
// sqlext.OpenDisposablePostgres accepts.
func createIntervalProbeTable(t *testing.T, db *sql.DB) string {
	t.Helper()
	table := fmt.Sprintf("sqlext_exec_it_interval_%d", time.Now().UnixNano())
	_, err := db.ExecContext(testContext(t), "CREATE TABLE "+table+" (tag text PRIMARY KEY, delay interval)")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), "DROP TABLE "+table)
		assert.NoError(t, err)
	})
	return table
}

// The tags sort in the order of the rows. text is what PostgreSQL 16 prints
// in its default IntervalStyle, postgres. Each component reaches its minimum
// and maximum, and the l1 and l2 rows come within one unit of the two
// combinations, all components at their minimum or all at their maximum,
// that PostgreSQL 17 and later reserve for -infinity and infinity.
var intervalProbeValues = []struct {
	tag   string
	value postgres.Interval
	text  string
	null  bool
}{
	{tag: "a mixed signs", value: mixedInterval, text: mixedIntervalText},
	{tag: "b one microsecond", value: postgres.Interval{Microseconds: 1}, text: "00:00:00.000001"},
	{tag: "c negative microsecond", value: postgres.Interval{Microseconds: -1}, text: "-00:00:00.000001"},
	{tag: "d half second", value: postgres.Interval{Microseconds: 500000}, text: "00:00:00.5"},
	{tag: "e over 24 hours", value: postgres.Interval{Days: 1, Microseconds: 25 * hour}, text: overDayIntervalText},
	{tag: "f positive clock after negative days", value: postgres.Interval{Days: -1, Microseconds: 123 * hour}, text: "-1 days +123:00:00"},
	// 2^53+1 microseconds is not exact in a float64.
	{tag: "g beyond float64 precision", value: postgres.Interval{Microseconds: 1<<53 + 1}, text: "2501999:47:34.740993"},
	{tag: "h zero", value: postgres.Interval{}, text: "00:00:00"},
	{
		tag: "i maximum months and microseconds", value: postgres.Interval{Months: math.MaxInt32, Microseconds: math.MaxInt64},
		text: "178956970 years 7 mons 2562047788:00:54.775807",
	},
	{
		tag: "j minimum months and microseconds", value: postgres.Interval{Months: math.MinInt32, Microseconds: math.MinInt64},
		text: "-178956970 years -8 mons -2562047788:00:54.775808",
	},
	{
		tag: "k minimum days", value: postgres.Interval{Days: math.MinInt32, Microseconds: math.MaxInt64},
		text: "-2147483648 days +2562047788:00:54.775807",
	},
	{
		tag: "l maximum days", value: postgres.Interval{Months: 1, Days: math.MaxInt32, Microseconds: math.MinInt64},
		text: "1 mon 2147483647 days -2562047788:00:54.775808",
	},
	{
		tag: "l1 maximum but one microsecond", value: nearMaxInterval,
		text: "178956970 years 7 mons 2147483647 days 2562047788:00:54.775806",
	},
	{
		tag: "l2 minimum but one day", value: nearMinInterval,
		text: "-178956970 years -8 mons -2147483647 days -2562047788:00:54.775808",
	},
	{tag: "m sql null", null: true},
}

// insertIntervalProbeValues sends every probe value as the text DriverValue
// returns, through the named parameter cast @delay::interval.
func insertIntervalProbeValues(t *testing.T, db *sql.DB, table string) {
	t.Helper()
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, delay) VALUES (@tag, @delay::interval)")
	for _, v := range intervalProbeValues {
		var value sqlext.ColumnValue[postgres.Interval]
		if !v.null {
			value = sqlext.NewColumnValue(v.value)
		}
		_, err := sqlext.ExecContext(testContext(t), db, insert,
			sqlext.BindParameterValue("tag", v.tag), sqlext.BindParameterValue("delay", value.DriverValue()))
		require.NoError(t, err, v.tag)
	}
}

type intervalComponents struct {
	Tag          string
	Months       int32
	Days         int32
	Microseconds int64
}

// The server stores exactly the components DriverValue sends. The components
// are read back with extract, whose numeric results PostgreSQL computes
// exactly, not by parsing interval text, and scanned with the typed binder.
func TestPostgresIntervalStoresComponents(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createIntervalProbeTable(t, db)
	insertIntervalProbeValues(t, db, table)

	rows, err := sqlext.QueryContext(testContext(t), db, prepareStatement(t, `
		SELECT tag,
			(extract(year FROM delay) * 12 + extract(month FROM delay))::int AS months,
			extract(day FROM delay)::int AS days,
			(extract(hour FROM delay) * 3600000000 + extract(minute FROM delay) * 60000000
				+ extract(microseconds FROM delay))::bigint AS microseconds
		FROM `+table+` WHERE delay IS NOT NULL ORDER BY tag`))
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		rows,
		sqlext.BindField("tag", func(r *intervalComponents, v string) error { r.Tag = v; return nil }),
		sqlext.BindField("months", func(r *intervalComponents, v int32) error { r.Months = v; return nil }),
		sqlext.BindField("days", func(r *intervalComponents, v int32) error { r.Days = v; return nil }),
		sqlext.BindField("microseconds", func(r *intervalComponents, v int64) error { r.Microseconds = v; return nil }),
	)
	require.NoError(t, err)
	var got []intervalComponents
	for rows.Next() {
		var record intervalComponents
		require.NoError(t, scanner.Scan(&record))
		got = append(got, record)
	}
	require.NoError(t, rows.Err())

	var want []intervalComponents
	for _, v := range intervalProbeValues {
		if !v.null {
			want = append(want, intervalComponents{Tag: v.tag, Months: v.value.Months, Days: v.value.Days, Microseconds: v.value.Microseconds})
		}
	}
	assert.Equal(t, want, got)
}

type intervalProbeRow struct {
	Tag      string
	Delay    sqlext.ColumnValue[postgres.Interval]
	Plain    postgres.Interval
	PlainSet bool
}

// lib/pq returns interval columns as postgres-style text in a []byte, and
// NULL as nil. The typed binders read that text back into the components
// that were sent: BindNullableField observes NULL, and BindField skips its
// setter for NULL but not for the zero-length interval.
func TestPostgresIntervalRoundTrip(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createIntervalProbeTable(t, db)
	insertIntervalProbeValues(t, db, table)
	ctx := testContext(t)

	var style string
	require.NoError(t, db.QueryRowContext(ctx, "SHOW IntervalStyle").Scan(&style))
	require.Equal(t, "postgres", style, "the tests expect the default IntervalStyle")

	raw, err := sqlext.QueryContext(ctx, db, prepareStatement(t, "SELECT delay FROM "+table+" ORDER BY tag"))
	require.NoError(t, err)
	defer func() { require.NoError(t, raw.Close()) }()
	var gotRaw []any
	for raw.Next() {
		var r any
		require.NoError(t, raw.Scan(&r))
		gotRaw = append(gotRaw, r)
	}
	require.NoError(t, raw.Err())
	wantRaw := make([]any, 0, len(intervalProbeValues))
	for _, v := range intervalProbeValues {
		if v.null {
			wantRaw = append(wantRaw, nil)
			continue
		}
		wantRaw = append(wantRaw, []byte(v.text))
	}
	assert.Equal(t, wantRaw, gotRaw, "lib/pq returns interval as postgres-style text, and NULL as nil")

	typed, err := sqlext.QueryContext(ctx, db, prepareStatement(t, "SELECT tag, delay, delay AS plain FROM "+table+" ORDER BY tag"))
	require.NoError(t, err)
	defer func() { require.NoError(t, typed.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		typed,
		sqlext.BindField("tag", func(r *intervalProbeRow, v string) error { r.Tag = v; return nil }),
		sqlext.BindNullableField("delay", func(r *intervalProbeRow, v sqlext.ColumnValue[postgres.Interval]) error { r.Delay = v; return nil }),
		sqlext.BindField("plain", func(r *intervalProbeRow, v postgres.Interval) error { r.Plain = v; r.PlainSet = true; return nil }),
	)
	require.NoError(t, err)
	var got []intervalProbeRow
	for typed.Next() {
		var record intervalProbeRow
		require.NoError(t, scanner.Scan(&record))
		got = append(got, record)
	}
	require.NoError(t, typed.Err())

	want := make([]intervalProbeRow, 0, len(intervalProbeValues))
	for _, v := range intervalProbeValues {
		if v.null {
			want = append(want, intervalProbeRow{Tag: v.tag})
			continue
		}
		want = append(want, intervalProbeRow{Tag: v.tag, Delay: sqlext.NewColumnValue(v.value), Plain: v.value, PlainSet: true})
	}
	require.Equal(t, want, got)
	assert.True(t, got[len(got)-1].Delay.IsNull(), "SQL NULL is observed as NULL")
	assert.False(t, got[len(got)-1].PlainSet, "BindField skips its setter for SQL NULL")
}

// Scan reads the default IntervalStyle only. In the other styles the text of
// an interval with days and a clock is rejected rather than misread. The style
// is changed with SET LOCAL inside a transaction that is rolled back, so the
// session keeps the default.
func TestPostgresIntervalRejectsOtherStyles(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	for _, style := range []string{"sql_standard", "postgres_verbose", "iso_8601"} {
		t.Run(style, func(t *testing.T) {
			tx, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer func() { require.NoError(t, tx.Rollback()) }()
			_, err = tx.ExecContext(ctx, "SET LOCAL IntervalStyle = "+style)
			require.NoError(t, err)

			var raw any
			require.NoError(t, tx.QueryRowContext(ctx, "SELECT $1::interval", "-1 days +04:05:06").Scan(&raw))
			var value sqlext.ColumnValue[postgres.Interval]
			require.ErrorIs(t, value.Scan(raw), sqlext.ErrColumnType, "text %q", raw)
			assert.True(t, value.IsNull())
		})
	}
}

// The two combinations reserved for infinity never reach the server as an
// interval: DriverValue sends text that the documented ::interval cast
// rejects, so nothing is stored, rather than an infinity on PostgreSQL 17 and
// later or a finite value on earlier versions. A server value with those
// components, which PostgreSQL 16 holds as a finite interval and later
// versions as an infinity, is rejected by Scan in either form.
func TestPostgresIntervalReservedRejected(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createIntervalProbeTable(t, db)
	ctx := testContext(t)
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, delay) VALUES (@tag, @delay::interval)")

	reserved := map[string]postgres.Interval{"maximum": reservedMaxInterval, "minimum": reservedMinInterval}
	for name, iv := range reserved {
		_, err := sqlext.ExecContext(ctx, db, insert,
			sqlext.BindParameterValue("tag", name),
			sqlext.BindParameterValue("delay", sqlext.NewColumnValue(iv).DriverValue()))
		var pqErr *pq.Error
		require.ErrorAs(t, err, &pqErr, name)
		assert.Equal(t, pq.ErrorCode("22007"), pqErr.Code, "invalid_datetime_format")
	}
	var count int64
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count))
	assert.Zero(t, count)

	for name, text := range map[string]string{
		"maximum": "+2147483647 months +2147483647 days +9223372036854775807 microseconds",
		"minimum": "-2147483648 months -2147483648 days -9223372036854775808 microseconds",
	} {
		var raw any
		require.NoError(t, db.QueryRowContext(ctx, "SELECT $1::interval", text).Scan(&raw), name)
		value := sqlext.NewColumnValue(mixedInterval)
		require.ErrorIs(t, value.Scan(raw), sqlext.ErrColumnType, "%s: %q", name, raw)
		assert.True(t, value.IsNull())
	}
}
