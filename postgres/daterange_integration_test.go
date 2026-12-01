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
	// dateRangeNullTag tags the probe row that holds SQL NULL.
	dateRangeNullTag = "null daterange"
	// dateRangeFactsColumns reads what PostgreSQL itself reports about the
	// daterange expression %[1]s: its range functions, and its bounds as
	// Julian days, which the server computes as integers.
	dateRangeFactsColumns = "isempty(%[1]s), lower_inf(%[1]s), upper_inf(%[1]s), lower_inc(%[1]s), upper_inc(%[1]s), " +
		"lower(%[1]s) - 'J0'::date, upper(%[1]s) - 'J0'::date"
)

// dateRangeFacts is a daterange as the server describes it, apart from the
// text this package formats and parses. A canonical range has an inclusive
// lower bound and an exclusive upper bound, where it has them.
type dateRangeFacts struct {
	Empty, LowerInf, UpperInf, LowerInc, UpperInc bool
	Lower, Upper                                  sql.NullInt64
}

func (f *dateRangeFacts) dest() []any {
	return []any{&f.Empty, &f.LowerInf, &f.UpperInf, &f.LowerInc, &f.UpperInc, &f.Lower, &f.Upper}
}

// facts computes what the server should report for p, with the Julian days
// computed by the time package.
func (p dateRangeProbe) facts() dateRangeFacts {
	if p.empty {
		return dateRangeFacts{Empty: true}
	}
	var f dateRangeFacts
	if p.lower == nil {
		f.LowerInf = true
	} else {
		f.LowerInc = true
		f.Lower = sql.NullInt64{Int64: julianDay(p.lower.year, p.lower.month, p.lower.day), Valid: true}
	}
	if p.upper == nil {
		f.UpperInf = true
	} else {
		f.Upper = sql.NullInt64{Int64: julianDay(p.upper.year, p.upper.month, p.upper.day), Valid: true}
	}
	return f
}

// createDateRangeProbeTable creates a table with the probe prefix that
// sqlext.OpenDisposablePostgres accepts.
func createDateRangeProbeTable(t *testing.T, db *sql.DB) string {
	t.Helper()
	table := fmt.Sprintf("sqlext_exec_it_daterange_%d", time.Now().UnixNano())
	_, err := db.ExecContext(testContext(t), "CREATE TABLE "+table+" (tag text PRIMARY KEY, period daterange)")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), "DROP TABLE "+table)
		assert.NoError(t, err)
	})
	return table
}

// insertDateRangeProbeValues sends every probe value as the text DriverValue
// returns, through the named parameter cast @period::daterange, and one SQL
// NULL.
func insertDateRangeProbeValues(t *testing.T, db *sql.DB, table string) {
	t.Helper()
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, period) VALUES (@tag, @period::daterange)")
	for _, v := range dateRangeProbeValues {
		_, err := sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", v.name),
			sqlext.BindParameterValue("period", sqlext.NewColumnValue(v.dateRange(t)).DriverValue()))
		require.NoError(t, err, v.name)
	}
	_, err := sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", dateRangeNullTag),
		sqlext.BindParameterValue("period", sqlext.ColumnValue[postgres.DateRange]{}.DriverValue()))
	require.NoError(t, err)
}

// queryDateRangeFacts runs query, which reads a tag and the columns of
// dateRangeFactsColumns, and returns the facts by tag.
func queryDateRangeFacts(t *testing.T, db *sql.DB, query string) map[string]dateRangeFacts {
	t.Helper()
	rows, err := db.QueryContext(testContext(t), query)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	got := map[string]dateRangeFacts{}
	for rows.Next() {
		var tag string
		var f dateRangeFacts
		require.NoError(t, rows.Scan(append([]any{&tag}, f.dest()...)...))
		got[tag] = f
	}
	require.NoError(t, rows.Err())
	return got
}

// The server stores the range DriverValue sends, checked with its own range
// functions and Julian days, so that the check does not depend on this
// package's text. The server then prints exactly that text: DriverValue is
// already canonical. lib/pq returns a daterange column as text in a []byte,
// and NULL as nil, which differs from the stored empty range.
func TestPostgresDateRangeStoresArgument(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createDateRangeProbeTable(t, db)
	insertDateRangeProbeValues(t, db, table)

	var style string
	require.NoError(t, db.QueryRowContext(testContext(t), "SHOW DateStyle").Scan(&style))
	require.Equal(t, "ISO, MDY", style, "the tests expect the default DateStyle")

	facts := queryDateRangeFacts(t, db,
		"SELECT tag, "+fmt.Sprintf(dateRangeFactsColumns, "period")+" FROM "+table+" WHERE period IS NOT NULL")
	want := map[string]dateRangeFacts{}
	for _, v := range dateRangeProbeValues {
		want[v.name] = v.facts()
	}
	assert.Equal(t, want, facts)

	isNull := queryDateTable(t, db, "SELECT tag, period IS NULL FROM "+table)
	wantNull := map[string]any{dateRangeNullTag: true}
	for _, v := range dateRangeProbeValues {
		wantNull[v.name] = false
	}
	assert.Equal(t, wantNull, isNull, "only NULL is stored as NULL; the empty range is not")

	raw := queryDateTable(t, db, "SELECT tag, period FROM "+table)
	assert.Nil(t, raw[dateRangeNullTag], "lib/pq returns NULL as nil")
	for _, v := range dateRangeProbeValues {
		assert.Equal(t, []byte(v.text), raw[v.name], "%s: lib/pq returns the server's canonical text as []byte", v.name)
	}
}

type dateRangeProbeRow struct {
	Tag      string
	Period   sqlext.ColumnValue[postgres.DateRange]
	Plain    postgres.DateRange
	PlainSet bool
	Text     sqlext.ColumnValue[postgres.DateRange]
}

// The typed binders read a native daterange column and a daterange::text
// projection back into the DateRange that was sent. BindNullableField tells
// NULL from the empty range, and BindField skips its setter for NULL only.
func TestPostgresDateRangeRoundTrip(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createDateRangeProbeTable(t, db)
	insertDateRangeProbeValues(t, db, table)

	typed, err := sqlext.QueryContext(testContext(t), db, prepareStatement(t,
		"SELECT tag, period, period AS plain, period::text AS text FROM "+table+" ORDER BY tag"))
	require.NoError(t, err)
	defer func() { require.NoError(t, typed.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		typed,
		sqlext.BindField("tag", func(r *dateRangeProbeRow, v string) error { r.Tag = v; return nil }),
		sqlext.BindNullableField("period", func(r *dateRangeProbeRow, v sqlext.ColumnValue[postgres.DateRange]) error {
			r.Period = v
			return nil
		}),
		sqlext.BindField("plain", func(r *dateRangeProbeRow, v postgres.DateRange) error { r.Plain = v; r.PlainSet = true; return nil }),
		sqlext.BindNullableField("text", func(r *dateRangeProbeRow, v sqlext.ColumnValue[postgres.DateRange]) error { r.Text = v; return nil }),
	)
	require.NoError(t, err)
	got := map[string]dateRangeProbeRow{}
	for typed.Next() {
		var record dateRangeProbeRow
		require.NoError(t, scanner.Scan(&record))
		got[record.Tag] = record
	}
	require.NoError(t, typed.Err())

	want := map[string]dateRangeProbeRow{dateRangeNullTag: {Tag: dateRangeNullTag}}
	for _, v := range dateRangeProbeValues {
		r := v.dateRange(t)
		want[v.name] = dateRangeProbeRow{Tag: v.name, Period: sqlext.NewColumnValue(r), Plain: r, PlainSet: true, Text: sqlext.NewColumnValue(r)}
	}
	assert.Equal(t, want, got)
	assert.True(t, got[dateRangeNullTag].Period.IsNull(), "SQL NULL is observed as NULL")
	assert.False(t, got[dateRangeNullTag].PlainSet, "BindField skips its setter for SQL NULL")
	empty := got[emptyDateRangeProbe().name]
	assert.False(t, empty.Period.IsNull(), "the empty range is not NULL")
	assert.True(t, empty.Period.Value().IsEmpty())
	assert.True(t, empty.PlainSet, "BindField calls its setter for the empty range")
}

// PostgreSQL canonicalizes the ranges it is given: inclusive upper and
// exclusive lower bounds become the neighboring day, and a range without
// dates becomes empty. Scan reads the canonical result as the DateRange that
// NewDateRange builds from canonical bounds, and the server itself confirms
// that it equals the range DriverValue sends.
func TestPostgresDateRangeServerCanonicalizes(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	jan1 := datePtr(t, 2024, time.January, 1)
	feb1 := datePtr(t, 2024, time.February, 1)
	tests := []struct {
		name string
		expr string
		want postgres.DateRange
	}{
		{"inclusive upper", "daterange('2024-01-01', '2024-01-31', '[]')", mustDateRange(t, jan1, feb1)},
		{"exclusive lower", "'(2023-12-31,2024-02-01)'::daterange", mustDateRange(t, jan1, feb1)},
		{"exclusive lower, inclusive upper", "'(2023-12-31,2024-01-31]'::daterange", mustDateRange(t, jan1, feb1)},
		{
			"inclusive single day", "'[2024-02-29,2024-02-29]'::daterange",
			mustDateRange(t, datePtr(t, 2024, time.February, 29), datePtr(t, 2024, time.March, 1)),
		},
		{"equal bounds", "daterange('2024-01-01', '2024-01-01')", postgres.DateRange{}},
		{"exclusive neighbors", "'(2024-01-01,2024-01-02)'::daterange", postgres.DateRange{}},
		{"upper-case EMPTY", "'EMPTY'::daterange", postgres.DateRange{}},
		{"inclusive upper, unbounded below", "'(,2024-01-31]'::daterange", mustDateRange(t, nil, feb1)},
		{"exclusive lower, unbounded above", "'(2023-12-31,)'::daterange", mustDateRange(t, jan1, nil)},
		{"inclusive omitted bounds", "'[,]'::daterange", mustDateRange(t, nil, nil)},
		{"null bounds", "daterange(NULL, NULL, '[]')", mustDateRange(t, nil, nil)},
		{"white space and quotes", `' [ "2024-01-01" , 2024-02-01 ) '::daterange`, mustDateRange(t, jan1, feb1)},
		{
			"inclusive bc day", `'["0044-03-15 BC","0044-03-15 BC"]'::daterange`,
			mustDateRange(t, datePtr(t, -43, time.March, 15), datePtr(t, -43, time.March, 16)),
		},
		{
			"exclusive lower across eras", `'("0001-12-30 BC",0001-01-01]'::daterange`,
			mustDateRange(t, datePtr(t, 0, time.December, 31), datePtr(t, 1, time.January, 2)),
		},
		{
			"inclusive day before the maximum", "'[5874897-12-30,5874897-12-30]'::daterange",
			mustDateRange(t, datePtr(t, maxDateYear, time.December, 30), datePtr(t, maxDateYear, time.December, 31)),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var native, text sqlext.ColumnValue[postgres.DateRange]
			var equal bool
			row, err := sqlext.QueryRowContext(ctx, db, prepareStatement(t,
				"SELECT r, r::text, r = @want::daterange FROM (SELECT "+tt.expr+" AS r) AS s"),
				sqlext.BindParameterValue("want", sqlext.NewColumnValue(tt.want).DriverValue()))
			require.NoError(t, err)
			require.NoError(t, row.Scan(&native, &text, &equal))
			assert.Equal(t, sqlext.NewColumnValue(tt.want), native)
			assert.Equal(t, sqlext.NewColumnValue(tt.want), text)
			assert.True(t, equal, "the server compares the range to the one DriverValue sends")
		})
	}
}

// PostgreSQL 16 cannot store a range whose inclusive upper bound, or exclusive
// lower bound, is the last date it accepts, because the canonical bound would
// be the next day. A range that contains that date is unbounded above, and
// stays so through DriverValue and Scan; the server confirms which ranges
// contain the date.
func TestPostgresDateRangeMaximumDate(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)

	for name, query := range map[string]string{
		"inclusive upper bound": "SELECT daterange('5874897-12-30', 'J0'::date + 2147483493, '[]')",
		"inclusive upper text":  "SELECT '[5874897-12-30,5874897-12-31]'::daterange",
		"exclusive lower bound": "SELECT daterange('J0'::date + 2147483493, NULL, '(]')",
	} {
		var raw any
		err := db.QueryRowContext(ctx, query).Scan(&raw)
		var pqErr *pq.Error
		require.ErrorAs(t, err, &pqErr, name)
		assert.Equal(t, pq.ErrorCode("22008"), pqErr.Code, "%s: datetime_field_overflow", name)
	}

	maximum := datePtr(t, maxDateYear, time.December, 31)
	including := mustDateRange(t, maximum, nil)
	excluding := mustDateRange(t, datePtr(t, maxDateYear, time.December, 30), maximum)
	query := prepareStatement(t, `SELECT r, upper_inf(r), r @> ('J0'::date + 2147483493)
		FROM (SELECT @period::daterange AS r) AS s`)
	for name, tt := range map[string]struct {
		r                  postgres.DateRange
		upperInf, contains bool
	}{
		"including the maximum date": {including, true, true},
		"excluding the maximum date": {excluding, false, false},
	} {
		var scanned sqlext.ColumnValue[postgres.DateRange]
		var upperInf, contains bool
		row, err := sqlext.QueryRowContext(ctx, db, query, sqlext.BindParameterValue("period", sqlext.NewColumnValue(tt.r).DriverValue()))
		require.NoError(t, err, name)
		require.NoError(t, row.Scan(&scanned, &upperInf, &contains), name)
		assert.Equal(t, sqlext.NewColumnValue(tt.r), scanned, name)
		assert.Equal(t, tt.upperInf, upperInf, name)
		assert.Equal(t, tt.contains, contains, "%s: contains the maximum date", name)
	}

	var seeded sqlext.ColumnValue[postgres.DateRange]
	require.NoError(t, db.QueryRowContext(ctx, "SELECT daterange('J0'::date + 2147483493, NULL)").Scan(&seeded))
	assert.Equal(t, sqlext.NewColumnValue(including), seeded, "a range seeded by the server from the Julian day")
}

// PostgreSQL keeps the bounds infinity and -infinity apart from omitted
// bounds: lower_inf and upper_inf report false for them, and an infinite upper
// bound may stay inclusive. lib/pq returns their text, which Scan rejects
// rather than reading as unbounded.
func TestPostgresDateRangeRejectsInfinity(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	tests := []struct {
		expr               string
		text               string
		lowerInf, upperInf bool
	}{
		{"daterange('-infinity', 'infinity')", "[-infinity,infinity)", false, false},
		{"'[-infinity,infinity]'::daterange", "[-infinity,infinity]", false, false},
		{"daterange('-infinity', '2024-01-01')", "[-infinity,2024-01-01)", false, false},
		{"daterange('2024-01-01', 'infinity')", "[2024-01-01,infinity)", false, false},
		{"daterange(NULL, 'infinity')", "(,infinity)", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			var raw any
			var lowerInf, upperInf bool
			require.NoError(t, db.QueryRowContext(ctx,
				"SELECT r, lower_inf(r), upper_inf(r) FROM (SELECT "+tt.expr+" AS r) AS s").Scan(&raw, &lowerInf, &upperInf))
			assert.Equal(t, []byte(tt.text), raw)
			assert.Equal(t, tt.lowerInf, lowerInf, "lower_inf")
			assert.Equal(t, tt.upperInf, upperInf, "upper_inf")
			value := sqlext.NewColumnValue(mustDateRange(t, nil, nil))
			require.ErrorIs(t, value.Scan(raw), sqlext.ErrColumnType)
			assert.True(t, value.IsNull())
		})
	}
}

// The bounds DriverValue sends are ISO dates, which PostgreSQL reads as the
// same dates whatever the session's DateStyle. The style is changed with SET
// LOCAL inside a transaction that is rolled back, so the session keeps the
// default.
func TestPostgresDateRangeArgumentIgnoresDateStyle(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	query := prepareStatement(t, "SELECT "+fmt.Sprintf(dateRangeFactsColumns, "r")+" FROM (SELECT @period::daterange AS r) AS s")
	for _, style := range []string{"SQL, YMD", "German, YMD", "Postgres, DMY"} {
		t.Run(style, func(t *testing.T) {
			tx, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer func() { require.NoError(t, tx.Rollback()) }()
			_, err = tx.ExecContext(ctx, "SET LOCAL DateStyle = '"+style+"'")
			require.NoError(t, err)
			for _, v := range dateRangeProbeValues {
				var got dateRangeFacts
				row, err := sqlext.QueryRowContext(ctx, tx, query,
					sqlext.BindParameterValue("period", sqlext.NewColumnValue(v.dateRange(t)).DriverValue()))
				require.NoError(t, err, v.name)
				require.NoError(t, row.Scan(got.dest()...), v.name)
				assert.Equal(t, v.facts(), got, v.name)
			}
		})
	}
}
