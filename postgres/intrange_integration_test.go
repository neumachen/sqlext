//go:build integration

package postgres_test

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/neumachen/sqlext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// intRangeNullTag tags the probe row that holds SQL NULL.
	intRangeNullTag = "null range"
	// intRangeFactsColumns reads what PostgreSQL itself reports about the
	// range expression %[1]s: its type, its range functions and its bounds as
	// integers, apart from the text this package formats and parses.
	intRangeFactsColumns = "pg_typeof(%[1]s)::text, isempty(%[1]s), lower_inf(%[1]s), upper_inf(%[1]s), " +
		"lower_inc(%[1]s), upper_inc(%[1]s), lower(%[1]s)::int8, upper(%[1]s)::int8"
)

// intRangeFacts is an integer range as the server describes it. A canonical
// range has an inclusive lower bound and an exclusive upper bound, where it
// has them.
type intRangeFacts struct {
	Type                                          string
	Empty, LowerInf, UpperInf, LowerInc, UpperInc bool
	Lower, Upper                                  sql.NullInt64
}

func (f *intRangeFacts) dest() []any {
	return []any{&f.Type, &f.Empty, &f.LowerInf, &f.UpperInf, &f.LowerInc, &f.UpperInc, &f.Lower, &f.Upper}
}

// facts computes what the server should report for p.
func (k intRangeKind[B, R]) facts(p intRangeProbe[B]) intRangeFacts {
	f := intRangeFacts{Type: k.pgType}
	if p.empty {
		f.Empty = true
		return f
	}
	if p.lower == nil {
		f.LowerInf = true
	} else {
		f.LowerInc = true
		f.Lower = sql.NullInt64{Int64: int64(*p.lower), Valid: true}
	}
	if p.upper == nil {
		f.UpperInf = true
	} else {
		f.Upper = sql.NullInt64{Int64: int64(*p.upper), Valid: true}
	}
	return f
}

// elemType is the PostgreSQL type of the bounds, int4 or int8.
func (k intRangeKind[B, R]) elemType() string {
	return strings.TrimSuffix(k.pgType, "range")
}

// boundText returns n as PostgreSQL prints it.
func boundText[B int32 | int64](n B) string {
	return strconv.FormatInt(int64(n), 10)
}

// createIntRangeProbeTable creates a table with the probe prefix that
// sqlext.OpenDisposablePostgres accepts, and fills it with every probe value,
// sent as the text DriverValue returns through the named parameter cast
// @r::int4range or @r::int8range, and one SQL NULL.
func createIntRangeProbeTable[B int32 | int64, R intRange[B]](t *testing.T, db *sql.DB, k intRangeKind[B, R]) string {
	t.Helper()
	table := fmt.Sprintf("sqlext_exec_it_%s_%d", k.pgType, time.Now().UnixNano())
	_, err := db.ExecContext(testContext(t), "CREATE TABLE "+table+" (tag text PRIMARY KEY, r "+k.pgType+")")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, dropErr := db.ExecContext(context.Background(), "DROP TABLE "+table)
		assert.NoError(t, dropErr)
	})
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, r) VALUES (@tag, @r::"+k.pgType+")")
	for _, p := range k.probes {
		_, err = sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", p.name),
			sqlext.BindParameterValue("r", sqlext.NewColumnValue(k.probeRange(t, p)).DriverValue()))
		require.NoError(t, err, p.name)
	}
	_, err = sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", intRangeNullTag),
		sqlext.BindParameterValue("r", sqlext.ColumnValue[R]{}.DriverValue()))
	require.NoError(t, err)
	return table
}

// queryIntRangeFacts runs query, which reads a tag and the columns of
// intRangeFactsColumns, and returns the facts by tag.
func queryIntRangeFacts(t *testing.T, db *sql.DB, query string) map[string]intRangeFacts {
	t.Helper()
	rows, err := db.QueryContext(testContext(t), query)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	got := map[string]intRangeFacts{}
	for rows.Next() {
		var tag string
		var f intRangeFacts
		require.NoError(t, rows.Scan(append([]any{&tag}, f.dest()...)...))
		got[tag] = f
	}
	require.NoError(t, rows.Err())
	return got
}

// The server stores the range DriverValue sends, checked with its own range
// functions and integer bounds, so that the check does not depend on this
// package's text. The server then prints exactly that text: DriverValue is
// already canonical. lib/pq returns an integer range column as text in a
// []byte, and NULL as nil, which differs from the stored empty range.
func TestPostgresIntRangeStoresArgument(t *testing.T) {
	runIntRangeKinds(t, testPostgresIntRangeStoresArgument, testPostgresIntRangeStoresArgument)
}

func testPostgresIntRangeStoresArgument[B int32 | int64, R intRange[B]](t *testing.T, k intRangeKind[B, R]) {
	db := openDisposablePostgres(t)
	table := createIntRangeProbeTable(t, db, k)

	facts := queryIntRangeFacts(t, db, "SELECT tag, "+fmt.Sprintf(intRangeFactsColumns, "r")+" FROM "+table+" WHERE r IS NOT NULL")
	want := map[string]intRangeFacts{}
	for _, p := range k.probes {
		want[p.name] = k.facts(p)
	}
	assert.Equal(t, want, facts)

	isNull := queryDateTable(t, db, "SELECT tag, r IS NULL FROM "+table)
	wantNull := map[string]any{intRangeNullTag: true}
	for _, p := range k.probes {
		wantNull[p.name] = false
	}
	assert.Equal(t, wantNull, isNull, "only NULL is stored as NULL; the empty range is not")

	raw := queryDateTable(t, db, "SELECT tag, r FROM "+table)
	assert.Nil(t, raw[intRangeNullTag], "lib/pq returns NULL as nil")
	for _, p := range k.probes {
		assert.Equal(t, []byte(p.text), raw[p.name], "%s: lib/pq returns the server's canonical text as []byte", p.name)
	}
}

type intRangeProbeRow[R sqlext.ColumnType] struct {
	Tag      string
	Native   sqlext.ColumnValue[R]
	Plain    R
	PlainSet bool
	Text     sqlext.ColumnValue[R]
}

// The typed binders read a native column and a ::text projection back into
// the range that was sent. BindNullableField tells NULL from the empty range,
// and BindField skips its setter for NULL only.
func TestPostgresIntRangeRoundTrip(t *testing.T) {
	runIntRangeKinds(t, testPostgresIntRangeRoundTrip, testPostgresIntRangeRoundTrip)
}

func testPostgresIntRangeRoundTrip[B int32 | int64, R intRange[B]](t *testing.T, k intRangeKind[B, R]) {
	db := openDisposablePostgres(t)
	table := createIntRangeProbeTable(t, db, k)

	typed, err := sqlext.QueryContext(testContext(t), db, prepareStatement(t,
		"SELECT tag, r AS native, r AS plain, r::text AS text FROM "+table+" ORDER BY tag"))
	require.NoError(t, err)
	defer func() { require.NoError(t, typed.Close()) }()
	type row = intRangeProbeRow[R]
	scanner, err := sqlext.NewRowScanner(
		typed,
		sqlext.BindField("tag", func(r *row, v string) error { r.Tag = v; return nil }),
		sqlext.BindNullableField("native", func(r *row, v sqlext.ColumnValue[R]) error { r.Native = v; return nil }),
		sqlext.BindField("plain", func(r *row, v R) error { r.Plain = v; r.PlainSet = true; return nil }),
		sqlext.BindNullableField("text", func(r *row, v sqlext.ColumnValue[R]) error { r.Text = v; return nil }),
	)
	require.NoError(t, err)
	got := map[string]row{}
	for typed.Next() {
		var record row
		require.NoError(t, scanner.Scan(&record))
		got[record.Tag] = record
	}
	require.NoError(t, typed.Err())

	want := map[string]row{intRangeNullTag: {Tag: intRangeNullTag}}
	for _, p := range k.probes {
		r := k.probeRange(t, p)
		want[p.name] = row{Tag: p.name, Native: sqlext.NewColumnValue(r), Plain: r, PlainSet: true, Text: sqlext.NewColumnValue(r)}
	}
	assert.Equal(t, want, got)
	assert.True(t, got[intRangeNullTag].Native.IsNull(), "SQL NULL is observed as NULL")
	assert.False(t, got[intRangeNullTag].PlainSet, "BindField skips its setter for SQL NULL")
	empty := got[intRangeProbeEmpty]
	assert.False(t, empty.Native.IsNull(), "the empty range is not NULL")
	assert.True(t, empty.Native.Value().IsEmpty())
	assert.True(t, empty.PlainSet, "BindField calls its setter for the empty range")
}

// PostgreSQL canonicalizes the ranges it is given: inclusive upper and
// exclusive lower bounds become the neighboring integer, and a range without
// integers becomes empty. Scan reads the canonical result as the range the
// constructor builds from canonical bounds, and the server itself confirms
// that it equals the range DriverValue sends.
func TestPostgresIntRangeServerCanonicalizes(t *testing.T) {
	runIntRangeKinds(t, testPostgresIntRangeServerCanonicalizes, testPostgresIntRangeServerCanonicalizes)
}

func testPostgresIntRangeServerCanonicalizes[B int32 | int64, R intRange[B]](t *testing.T, k intRangeKind[B, R]) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	minimum, maximum := k.minimum, k.maximum
	minText, maxText := boundText(minimum), boundText(maximum)
	one, ten := elem[B](1), elem[B](10)
	var empty R
	tests := []struct {
		name string
		expr string // %[1]s is the range type
		want R
	}{
		{"inclusive upper", "%[1]s(1, 9, '[]')", k.mustRange(t, one, ten)},
		{"exclusive lower", "'(0,10)'::%[1]s", k.mustRange(t, one, ten)},
		{"both brackets flipped", "'(0,9]'::%[1]s", k.mustRange(t, one, ten)},
		{"inclusive single integer", "'[5,5]'::%[1]s", k.mustRange(t, elem[B](5), elem[B](6))},
		{"equal integer arguments", "%[1]s(5, 5)", empty},
		{"exclusive neighbors", "'(5,6)'::%[1]s", empty},
		{"EMPTY in upper case", "'EMPTY'::%[1]s", empty},
		{"inclusive upper, unbounded below", "'(,9]'::%[1]s", k.mustRange(t, nil, ten)},
		{"exclusive lower, no upper", "'(0,)'::%[1]s", k.mustRange(t, one, nil)},
		{"inclusive brackets, no bounds", "'[,]'::%[1]s", k.mustRange(t, nil, nil)},
		{"NULL arguments", "%[1]s(NULL, NULL, '[]')", k.mustRange(t, nil, nil)},
		{"white space and quotes", `' [ "1" , 10 ) '::%[1]s`, k.mustRange(t, one, ten)},
		{"plus sign and leading zeros", "'[+01,010)'::%[1]s", k.mustRange(t, one, ten)},
		{"exclusive lower at the minimum", "'(" + minText + ",0)'::%[1]s", k.mustRange(t, elem(minimum+1), elem[B](0))},
		{"inclusive minimum only", "'[" + minText + "," + minText + "]'::%[1]s", k.mustRange(t, &minimum, elem(minimum+1))},
		{
			"inclusive maximum predecessor", "'[" + boundText(maximum-1) + "," + boundText(maximum-1) + "]'::%[1]s",
			k.mustRange(t, elem(maximum-1), &maximum),
		},
		{"maximum unbounded above", "%[1]s(" + maxText + ", NULL)", k.mustRange(t, &maximum, nil)},
		{"inclusive maximum, unbounded above", "'[" + maxText + ",]'::%[1]s", k.mustRange(t, &maximum, nil)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var native, text sqlext.ColumnValue[R]
			var equal bool
			row, err := sqlext.QueryRowContext(ctx, db, prepareStatement(t,
				"SELECT r, r::text, r = @want::"+k.pgType+" FROM (SELECT "+fmt.Sprintf(tt.expr, k.pgType)+" AS r) AS s"),
				sqlext.BindParameterValue("want", sqlext.NewColumnValue(tt.want).DriverValue()))
			require.NoError(t, err)
			require.NoError(t, row.Scan(&native, &text, &equal))
			assert.Equal(t, sqlext.NewColumnValue(tt.want), native)
			assert.Equal(t, sqlext.NewColumnValue(tt.want), text)
			assert.True(t, equal, "the server compares the range to the one DriverValue sends")
		})
	}
}

// PostgreSQL cannot store a range whose inclusive upper bound, or exclusive
// lower bound, is the maximum of its bound type, because the canonical bound
// would be the next integer. A range that contains the maximum is unbounded
// above, and stays so through DriverValue and Scan; the server confirms which
// ranges contain the maximum and the minimum.
func TestPostgresIntRangeExtremes(t *testing.T) {
	runIntRangeKinds(t, testPostgresIntRangeExtremes, testPostgresIntRangeExtremes)
}

func testPostgresIntRangeExtremes[B int32 | int64, R intRange[B]](t *testing.T, k intRangeKind[B, R]) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	minimum, maximum := k.minimum, k.maximum
	maxText := boundText(maximum)

	for name, expr := range map[string]string{
		"inclusive maximum upper argument":     "%[1]s(1, " + maxText + ", '[]')",
		"inclusive upper text":                 "'[1," + maxText + "]'::%[1]s",
		"inclusive maximum only":               "'[" + maxText + "," + maxText + "]'::%[1]s",
		"exclusive maximum lower argument":     "%[1]s(" + maxText + ", NULL, '(]')",
		"exclusive lower text":                 "'(" + maxText + ",)'::%[1]s",
		"inclusive upper bound, no lower text": "'(," + maxText + "]'::%[1]s",
	} {
		var raw any
		err := db.QueryRowContext(ctx, "SELECT "+fmt.Sprintf(expr, k.pgType)).Scan(&raw)
		var pqErr *pq.Error
		require.ErrorAs(t, err, &pqErr, name)
		assert.Equal(t, pq.ErrorCode("22003"), pqErr.Code, "%s: numeric_value_out_of_range", name)
	}

	elemType := k.elemType()
	query := prepareStatement(t, `SELECT r, pg_typeof(r)::text, lower_inf(r), upper_inf(r),
		r @> @minimum::`+elemType+`, r @> @maximum::`+elemType+`
		FROM (SELECT @r::`+k.pgType+` AS r) AS s`)
	for name, tt := range map[string]struct {
		r                                  R
		lowerInf, upperInf, hasMin, hasMax bool
	}{
		"including the maximum":           {k.mustRange(t, &maximum, nil), false, true, false, true},
		"excluding the maximum":           {k.mustRange(t, elem(maximum-1), &maximum), false, false, false, false},
		"from the minimum to the maximum": {k.mustRange(t, &minimum, &maximum), false, false, true, false},
		"including the minimum":           {k.mustRange(t, &minimum, elem(minimum+1)), false, false, true, false},
		"unbounded below, to the minimum": {k.mustRange(t, nil, &minimum), true, false, false, false},
		intRangeProbeUnbounded:            {k.mustRange(t, nil, nil), true, true, true, true},
		"minimum to unbounded above":      {k.mustRange(t, &minimum, nil), false, true, true, true},
		"unbounded below, to maximum":     {k.mustRange(t, nil, &maximum), true, false, true, false},
	} {
		var scanned sqlext.ColumnValue[R]
		var pgType string
		var lowerInf, upperInf, hasMin, hasMax bool
		row, err := sqlext.QueryRowContext(ctx, db, query,
			sqlext.BindParameterValue("r", sqlext.NewColumnValue(tt.r).DriverValue()),
			sqlext.BindParameterValue("minimum", boundText(minimum)),
			sqlext.BindParameterValue("maximum", maxText))
		require.NoError(t, err, name)
		require.NoError(t, row.Scan(&scanned, &pgType, &lowerInf, &upperInf, &hasMin, &hasMax), name)
		assert.Equal(t, sqlext.NewColumnValue(tt.r), scanned, name)
		assert.Equal(t, k.pgType, pgType, "%s: the explicit cast sets the parameter type", name)
		assert.Equal(t, tt.lowerInf, lowerInf, "%s: lower_inf", name)
		assert.Equal(t, tt.upperInf, upperInf, "%s: upper_inf", name)
		assert.Equal(t, tt.hasMin, hasMin, "%s: contains the minimum", name)
		assert.Equal(t, tt.hasMax, hasMax, "%s: contains the maximum", name)
	}
}
