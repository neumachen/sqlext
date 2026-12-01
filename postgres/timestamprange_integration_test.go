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
	// timestampRangeNullTag tags the probe row that holds SQL NULL.
	timestampRangeNullTag = "null tsrange"
	// timestampRangeFactsColumns reads what PostgreSQL itself reports about
	// the tsrange expression %[1]s: its range functions, and each bound as a
	// Julian day and microseconds since midnight, which the server computes as
	// exact integers, as timestampParts does.
	timestampRangeFactsColumns = "isempty(%[1]s), lower_inf(%[1]s), upper_inf(%[1]s), lower_inc(%[1]s), upper_inc(%[1]s), " +
		"lower(%[1]s)::date - 'J0'::date, (EXTRACT(EPOCH FROM lower(%[1]s)::time) * 1000000)::bigint, " +
		"upper(%[1]s)::date - 'J0'::date, (EXTRACT(EPOCH FROM upper(%[1]s)::time) * 1000000)::bigint"
)

// timestampRangeFacts is a tsrange as the server describes it, apart from the
// text this package formats and parses.
type timestampRangeFacts struct {
	Empty, LowerInf, UpperInf, LowerInc, UpperInc bool
	LowerDay, LowerMicroseconds                   sql.NullInt64
	UpperDay, UpperMicroseconds                   sql.NullInt64
}

func (f *timestampRangeFacts) dest() []any {
	return []any{
		&f.Empty, &f.LowerInf, &f.UpperInf, &f.LowerInc, &f.UpperInc,
		&f.LowerDay, &f.LowerMicroseconds, &f.UpperDay, &f.UpperMicroseconds,
	}
}

// endpointFacts computes the Julian day and the microseconds since midnight of
// e with the time package and plain arithmetic.
func (e *timestampRangeEndpoint) endpointFacts() (day, microseconds sql.NullInt64) {
	return sql.NullInt64{Int64: julianDay(e.year, e.month, e.day), Valid: true},
		sql.NullInt64{Int64: probeMicroseconds(e.hour, e.minute, e.second, e.microsecond), Valid: true}
}

// facts computes what the server should report for p. PostgreSQL reports an
// omitted bound as infinite and exclusive, and the empty range as neither.
func (p timestampRangeProbe) facts() timestampRangeFacts {
	if p.empty {
		return timestampRangeFacts{Empty: true}
	}
	f := timestampRangeFacts{LowerInf: p.lower == nil, UpperInf: p.upper == nil}
	if p.lower != nil {
		f.LowerInc = p.lower.inclusive
		f.LowerDay, f.LowerMicroseconds = p.lower.endpointFacts()
	}
	if p.upper != nil {
		f.UpperInc = p.upper.inclusive
		f.UpperDay, f.UpperMicroseconds = p.upper.endpointFacts()
	}
	return f
}

// createTimestampRangeProbeTable creates a table with the probe prefix that
// sqlext.OpenDisposablePostgres accepts.
func createTimestampRangeProbeTable(t *testing.T, db *sql.DB) string {
	t.Helper()
	table := fmt.Sprintf("sqlext_exec_it_tsrange_%d", time.Now().UnixNano())
	_, err := db.ExecContext(testContext(t), "CREATE TABLE "+table+" (tag text PRIMARY KEY, span tsrange)")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), "DROP TABLE "+table)
		assert.NoError(t, err)
	})
	return table
}

// insertTimestampRangeProbeValues sends every probe value as the text
// DriverValue returns, through the named parameter cast @span::tsrange, and
// one SQL NULL.
func insertTimestampRangeProbeValues(t *testing.T, db *sql.DB, table string) {
	t.Helper()
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, span) VALUES (@tag, @span::tsrange)")
	for _, v := range timestampRangeProbeValues {
		_, err := sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", v.name),
			sqlext.BindParameterValue(timestampRangeColumn, sqlext.NewColumnValue(v.timestampRange(t)).DriverValue()))
		require.NoError(t, err, v.name)
	}
	_, err := sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", timestampRangeNullTag),
		sqlext.BindParameterValue(timestampRangeColumn, sqlext.ColumnValue[postgres.TimestampRange]{}.DriverValue()))
	require.NoError(t, err)
}

// queryTimestampRangeFacts runs query, which reads a tag and the columns of
// timestampRangeFactsColumns, and returns the facts by tag.
func queryTimestampRangeFacts(t *testing.T, db *sql.DB, query string) map[string]timestampRangeFacts {
	t.Helper()
	rows, err := db.QueryContext(testContext(t), query)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	got := map[string]timestampRangeFacts{}
	for rows.Next() {
		var tag string
		var f timestampRangeFacts
		require.NoError(t, rows.Scan(append([]any{&tag}, f.dest()...)...))
		got[tag] = f
	}
	require.NoError(t, rows.Err())
	return got
}

// The server stores the range DriverValue sends, checked with its own range
// functions and the exact integers of each bound, so that the check does not
// depend on this package's text. The server then prints exactly that text:
// DriverValue already holds the bounds and flags PostgreSQL keeps. lib/pq
// returns a tsrange column as text in a []byte, and NULL as nil, which differs
// from the stored empty range.
func TestPostgresTimestampRangeStoresArgument(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createTimestampRangeProbeTable(t, db)
	insertTimestampRangeProbeValues(t, db, table)

	var style string
	require.NoError(t, db.QueryRowContext(testContext(t), "SHOW DateStyle").Scan(&style))
	require.Equal(t, "ISO, MDY", style, "the tests expect the default DateStyle")

	facts := queryTimestampRangeFacts(t, db,
		"SELECT tag, "+fmt.Sprintf(timestampRangeFactsColumns, "span")+" FROM "+table+" WHERE span IS NOT NULL")
	want := map[string]timestampRangeFacts{}
	for _, v := range timestampRangeProbeValues {
		want[v.name] = v.facts()
	}
	assert.Equal(t, want, facts)

	isNull := queryDateTable(t, db, "SELECT tag, span IS NULL FROM "+table)
	wantNull := map[string]any{timestampRangeNullTag: true}
	for _, v := range timestampRangeProbeValues {
		wantNull[v.name] = false
	}
	assert.Equal(t, wantNull, isNull, "only NULL is stored as NULL; the empty range is not")

	raw := queryDateTable(t, db, "SELECT tag, span FROM "+table)
	assert.Nil(t, raw[timestampRangeNullTag], "lib/pq returns NULL as nil")
	for _, v := range timestampRangeProbeValues {
		assert.Equal(t, []byte(v.text), raw[v.name], "%s: lib/pq returns the server's text as []byte", v.name)
	}
}

type timestampRangeProbeRow struct {
	Tag      string
	Span     sqlext.ColumnValue[postgres.TimestampRange]
	Plain    postgres.TimestampRange
	PlainSet bool
	Text     sqlext.ColumnValue[postgres.TimestampRange]
}

// The typed binders read a native tsrange column and a tsrange::text
// projection back into the TimestampRange that was sent. BindNullableField
// tells NULL from the empty range, and BindField skips its setter for NULL
// only.
func TestPostgresTimestampRangeRoundTrip(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createTimestampRangeProbeTable(t, db)
	insertTimestampRangeProbeValues(t, db, table)

	typed, err := sqlext.QueryContext(testContext(t), db, prepareStatement(t,
		"SELECT tag, span, span AS plain, span::text AS text FROM "+table+" ORDER BY tag"))
	require.NoError(t, err)
	defer func() { require.NoError(t, typed.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		typed,
		sqlext.BindField("tag", func(r *timestampRangeProbeRow, v string) error { r.Tag = v; return nil }),
		sqlext.BindNullableField("span", func(r *timestampRangeProbeRow, v sqlext.ColumnValue[postgres.TimestampRange]) error {
			r.Span = v
			return nil
		}),
		sqlext.BindField("plain", func(r *timestampRangeProbeRow, v postgres.TimestampRange) error {
			r.Plain = v
			r.PlainSet = true
			return nil
		}),
		sqlext.BindNullableField("text", func(r *timestampRangeProbeRow, v sqlext.ColumnValue[postgres.TimestampRange]) error {
			r.Text = v
			return nil
		}),
	)
	require.NoError(t, err)
	got := map[string]timestampRangeProbeRow{}
	for typed.Next() {
		var record timestampRangeProbeRow
		require.NoError(t, scanner.Scan(&record))
		got[record.Tag] = record
	}
	require.NoError(t, typed.Err())

	want := map[string]timestampRangeProbeRow{timestampRangeNullTag: {Tag: timestampRangeNullTag}}
	for _, v := range timestampRangeProbeValues {
		r := v.timestampRange(t)
		want[v.name] = timestampRangeProbeRow{Tag: v.name, Span: sqlext.NewColumnValue(r), Plain: r, PlainSet: true, Text: sqlext.NewColumnValue(r)}
	}
	assert.Equal(t, want, got)
	assert.True(t, got[timestampRangeNullTag].Span.IsNull(), "SQL NULL is observed as NULL")
	assert.False(t, got[timestampRangeNullTag].PlainSet, "BindField skips its setter for SQL NULL")
	empty := got[timestampRangeProbeByName("empty range").name]
	assert.False(t, empty.Span.IsNull(), "the empty range is not NULL")
	assert.True(t, empty.Span.Value().IsEmpty())
	assert.True(t, empty.PlainSet, "BindField calls its setter for the empty range")
}

// PostgreSQL keeps the bounds and flags of a tsrange as given, except that
// equal bounds that are not both inclusive make the range empty and an
// omitted bound is always exclusive. Input it reads more loosely, such as
// unquoted bounds, white space, short clocks, trailing zeros, 24:00:00 and
// more than six fractional digits, it prints in the one form Scan reads. Scan
// reads each result as the TimestampRange NewTimestampRange builds, and the
// server itself confirms that it equals the range DriverValue sends.
func TestPostgresTimestampRangeServerNormalizes(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	jan1 := incl(2024, time.January, 1, 0, 0, 0, 0)
	tests := []struct {
		name string
		expr string
		want postgres.TimestampRange
	}{
		{"inclusive equal bounds", "'[2024-01-01,2024-01-01]'::tsrange", mustTimestampRange(t, jan1.bound(t), jan1.bound(t))},
		{"equal bounds, exclusive upper", "tsrange('2024-01-01', '2024-01-01', '[)')", postgres.TimestampRange{}},
		{"equal bounds, exclusive lower", "'(2024-01-01,2024-01-01]'::tsrange", postgres.TimestampRange{}},
		{"exclusive equal bounds", "'(2024-01-01,2024-01-01)'::tsrange", postgres.TimestampRange{}},
		{
			"exclusive bounds a microsecond apart stay non-empty", "'(2024-01-01,2024-01-01 00:00:00.000001)'::tsrange",
			timestampRangeProbeByName("exclusive bounds a microsecond apart").timestampRange(t),
		},
		{"inclusive omitted bounds", "'[,]'::tsrange", mustTimestampRange(t, nil, nil)},
		{"null bounds", "tsrange(NULL, NULL, '[]')", mustTimestampRange(t, nil, nil)},
		{"omitted upper given an inclusive bracket", "'[2024-01-01,]'::tsrange", mustTimestampRange(t, jan1.bound(t), nil)},
		{
			"omitted lower given an inclusive bracket", "'[,2024-02-01]'::tsrange",
			mustTimestampRange(t, nil, incl(2024, time.February, 1, 0, 0, 0, 0).bound(t)),
		},
		{"upper-case EMPTY", "'EMPTY'::tsrange", postgres.TimestampRange{}},
		{
			"white space and unquoted bounds", `' ( 2024-01-01 , "2024-02-01 00:00:00" ] '::tsrange`,
			timestampRangeProbeByName("exclusive lower, inclusive upper").timestampRange(t),
		},
		{
			"short clock and trailing zeros", `'["2024-01-01 12:34:56.500","2024-01-01 13:00"]'::tsrange`,
			mustTimestampRange(t, incl(2024, time.January, 1, 12, 34, 56, 500000).bound(t), incl(2024, time.January, 1, 13, 0, 0, 0).bound(t)),
		},
		{"24:00:00 is the next midnight", `'["2023-12-31 24:00:00",)'::tsrange`, mustTimestampRange(t, jan1.bound(t), nil)},
		{
			"sub-microsecond input rounds", `'["2024-01-01 00:00:00.0000004","2024-01-01 00:00:00.0000006"]'::tsrange`,
			mustTimestampRange(t, jan1.bound(t), incl(2024, time.January, 1, 0, 0, 0, 1).bound(t)),
		},
		{
			"sub-microsecond input rounds to equal exclusive bounds",
			`'("2024-01-01 00:00:00.0000004","2024-01-01 00:00:00.0000001")'::tsrange`,
			postgres.TimestampRange{},
		},
		{
			"inclusive bc timestamp", `'["0044-03-15 12:00 BC","0044-03-15 12:00:00 BC"]'::tsrange`,
			mustTimestampRange(t, incl(-43, time.March, 15, 12, 0, 0, 0).bound(t), incl(-43, time.March, 15, 12, 0, 0, 0).bound(t)),
		},
		{"exclusive bc equal bounds", `'("0044-03-15 12:00 BC","0044-03-15 12:00:00 BC"]'::tsrange`, postgres.TimestampRange{}},
		{
			"seeded endpoints of timestamp",
			fmt.Sprintf("tsrange('J0'::date + '0 microseconds'::interval, ('J0'::date + %d) + '%d microseconds'::interval, '()')",
				maxTimestampJulianDay, lastMicrosecondOfDay),
			mustTimestampRange(t, excl(minDateYear, time.November, 24, 0, 0, 0, 0).bound(t),
				excl(maxTimestampYear, time.December, 31, 23, 59, 59, 999999).bound(t)),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var native, text sqlext.ColumnValue[postgres.TimestampRange]
			var equal bool
			row, err := sqlext.QueryRowContext(ctx, db, prepareStatement(t,
				"SELECT r, r::text, r = @want::tsrange FROM (SELECT "+tt.expr+" AS r) AS s"),
				sqlext.BindParameterValue("want", sqlext.NewColumnValue(tt.want).DriverValue()))
			require.NoError(t, err)
			require.NoError(t, row.Scan(&native, &text, &equal))
			assert.Equal(t, sqlext.NewColumnValue(tt.want), native)
			assert.Equal(t, sqlext.NewColumnValue(tt.want), text)
			assert.True(t, equal, "the server compares the range to the one DriverValue sends")
		})
	}
}

// PostgreSQL rejects a lower bound after the upper bound, as NewTimestampRange
// does, even by a microsecond and whatever the flags.
func TestPostgresTimestampRangeRejectsReversedBounds(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	for _, expr := range []string{
		"'[2024-01-02,2024-01-01]'::tsrange",
		"tsrange('2024-01-01 00:00:00.000001', '2024-01-01', '()')",
	} {
		var raw any
		err := db.QueryRowContext(ctx, "SELECT "+expr).Scan(&raw)
		var pqErr *pq.Error
		require.ErrorAs(t, err, &pqErr, expr)
		assert.Equal(t, pq.ErrorCode("22000"), pqErr.Code, "%s: data_exception", expr)
	}
}

// PostgreSQL keeps the bounds infinity and -infinity apart from omitted
// bounds: lower_inf and upper_inf report false for them, and they keep their
// inclusive flag. lib/pq returns their text, which Scan rejects rather than
// reading as unbounded.
func TestPostgresTimestampRangeRejectsInfinity(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	tests := []struct {
		expr               string
		text               string
		lowerInf, upperInf bool
	}{
		{"tsrange('-infinity', 'infinity')", infiniteTimestampRangeText, false, false},
		{"'[-infinity,infinity]'::tsrange", inclusiveInfiniteTimestampRangeText, false, false},
		{"tsrange('-infinity', '2024-01-01')", `[-infinity,"2024-01-01 00:00:00")`, false, false},
		{"tsrange('2024-01-01', 'infinity')", `["2024-01-01 00:00:00",infinity)`, false, false},
		{"tsrange(NULL, 'infinity', '(]')", "(,infinity]", true, false},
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
			value := sqlext.NewColumnValue(mustTimestampRange(t, nil, nil))
			require.ErrorIs(t, value.Scan(raw), sqlext.ErrColumnType)
			assert.True(t, value.IsNull())
		})
	}
}

// The bounds DriverValue sends are ISO timestamps, which PostgreSQL reads as
// the same timestamps whatever the session's DateStyle. The style is changed
// with SET LOCAL inside a transaction that is rolled back, so the session
// keeps the default.
func TestPostgresTimestampRangeArgumentIgnoresDateStyle(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	query := prepareStatement(t, "SELECT "+fmt.Sprintf(timestampRangeFactsColumns, "r")+" FROM (SELECT @span::tsrange AS r) AS s")
	for _, style := range []string{"SQL, YMD", "German, YMD", "Postgres, MDY"} {
		t.Run(style, func(t *testing.T) {
			tx, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer func() { require.NoError(t, tx.Rollback()) }()
			_, err = tx.ExecContext(ctx, "SET LOCAL DateStyle = '"+style+"'")
			require.NoError(t, err)
			for _, v := range timestampRangeProbeValues {
				var got timestampRangeFacts
				row, err := sqlext.QueryRowContext(ctx, tx, query,
					sqlext.BindParameterValue(timestampRangeColumn, sqlext.NewColumnValue(v.timestampRange(t)).DriverValue()))
				require.NoError(t, err, v.name)
				require.NoError(t, row.Scan(got.dest()...), v.name)
				assert.Equal(t, v.facts(), got, v.name)
			}
		})
	}
}
