//go:build integration

package postgres_test

import (
	"context"
	"database/sql"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// numericRangeNullTag tags the probe row that holds SQL NULL.
	numericRangeNullTag = "null numrange"
	// numericRangeFactsColumns reads what PostgreSQL itself reports about the
	// numrange expression %[1]s: its range functions, the text numeric_out
	// prints for each bound, and the exact difference and equality of the
	// bounds, computed in numeric arithmetic by the server.
	numericRangeFactsColumns = "isempty(%[1]s), lower_inf(%[1]s), upper_inf(%[1]s), lower_inc(%[1]s), upper_inc(%[1]s), " +
		"lower(%[1]s)::text, upper(%[1]s)::text, (upper(%[1]s) - lower(%[1]s))::text, lower(%[1]s) = upper(%[1]s)"
)

// numericRangeFacts is a numrange as the server describes it, apart from the
// range text this package formats and parses.
type numericRangeFacts struct {
	Empty, LowerInf, UpperInf, LowerInc, UpperInc bool
	Lower, Upper, Width                           sql.NullString
	EqualBounds                                   sql.NullBool
}

func (f *numericRangeFacts) dest() []any {
	return []any{&f.Empty, &f.LowerInf, &f.UpperInf, &f.LowerInc, &f.UpperInc, &f.Lower, &f.Upper, &f.Width, &f.EqualBounds}
}

// numericWidth computes upper - lower with big.Rat, in the scale PostgreSQL
// gives a numeric difference: the larger scale of the two.
func numericWidth(t *testing.T, lower, upper string) string {
	t.Helper()
	scale := func(text string) int {
		_, fraction, _ := strings.Cut(text, ".")
		return len(fraction)
	}
	l, ok := new(big.Rat).SetString(lower)
	require.True(t, ok, lower)
	u, ok := new(big.Rat).SetString(upper)
	require.True(t, ok, upper)
	return new(big.Rat).Sub(u, l).FloatString(max(scale(lower), scale(upper)))
}

// facts computes what the server should report for p. PostgreSQL reports an
// omitted bound as infinite and exclusive, and the empty range as neither.
func (p numericRangeProbe) facts(t *testing.T) numericRangeFacts {
	t.Helper()
	if p.empty {
		return numericRangeFacts{Empty: true}
	}
	f := numericRangeFacts{LowerInf: p.lower == nil, UpperInf: p.upper == nil}
	if p.lower != nil {
		f.LowerInc = p.lower.inclusive
		f.Lower = sql.NullString{String: p.lower.text, Valid: true}
	}
	if p.upper != nil {
		f.UpperInc = p.upper.inclusive
		f.Upper = sql.NullString{String: p.upper.text, Valid: true}
	}
	if p.lower != nil && p.upper != nil {
		width := numericWidth(t, p.lower.text, p.upper.text)
		f.Width = sql.NullString{String: width, Valid: true}
		zero, ok := new(big.Rat).SetString(width)
		require.True(t, ok)
		f.EqualBounds = sql.NullBool{Bool: zero.Sign() == 0, Valid: true}
	}
	return f
}

// createNumericRangeProbeTable creates a table with the probe prefix that
// sqlext.OpenDisposablePostgres accepts.
func createNumericRangeProbeTable(t *testing.T, db *sql.DB) string {
	t.Helper()
	table := fmt.Sprintf("sqlext_exec_it_numrange_%d", time.Now().UnixNano())
	_, err := db.ExecContext(testContext(t), "CREATE TABLE "+table+" (tag text PRIMARY KEY, amounts numrange)")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), "DROP TABLE "+table)
		assert.NoError(t, err)
	})
	return table
}

// insertNumericRangeProbeValues sends every probe value as the text
// DriverValue returns, through the named parameter cast @amounts::numrange,
// and one SQL NULL.
func insertNumericRangeProbeValues(t *testing.T, db *sql.DB, table string) {
	t.Helper()
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, amounts) VALUES (@tag, @amounts::numrange)")
	for _, v := range numericRangeProbeValues {
		_, err := sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", v.name),
			sqlext.BindParameterValue(numericRangeColumn, sqlext.NewColumnValue(v.numericRange(t)).DriverValue()))
		require.NoError(t, err, v.name)
	}
	_, err := sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", numericRangeNullTag),
		sqlext.BindParameterValue(numericRangeColumn, sqlext.ColumnValue[postgres.NumericRange]{}.DriverValue()))
	require.NoError(t, err)
}

// queryNumericRangeFacts runs query, which reads a tag and the columns of
// numericRangeFactsColumns, and returns the facts by tag.
func queryNumericRangeFacts(t *testing.T, db *sql.DB, query string) map[string]numericRangeFacts {
	t.Helper()
	rows, err := db.QueryContext(testContext(t), query)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	got := map[string]numericRangeFacts{}
	for rows.Next() {
		var tag string
		var f numericRangeFacts
		require.NoError(t, rows.Scan(append([]any{&tag}, f.dest()...)...))
		got[tag] = f
	}
	require.NoError(t, rows.Err())
	return got
}

// The server stores the range DriverValue sends, checked with its own range
// functions, the text it prints for each bound, and the difference and
// equality of the bounds in its numeric arithmetic, so that the check does
// not depend on this package's range text. The adjacent probes differ by
// 1e-40, which the server keeps exactly. The server then prints exactly the
// text DriverValue sent: the probe bounds are spelled as numeric_out prints
// them. lib/pq returns a numrange column as text in a []byte, and NULL as
// nil, which differs from the stored empty range.
func TestPostgresNumericRangeStoresArgument(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createNumericRangeProbeTable(t, db)
	insertNumericRangeProbeValues(t, db, table)

	facts := queryNumericRangeFacts(t, db,
		"SELECT tag, "+fmt.Sprintf(numericRangeFactsColumns, numericRangeColumn)+" FROM "+table+" WHERE amounts IS NOT NULL")
	want := map[string]numericRangeFacts{}
	for _, v := range numericRangeProbeValues {
		want[v.name] = v.facts(t)
	}
	assert.Equal(t, want, facts)
	adjacent := facts[numericRangeProbeByName("adjacent, exclusive bounds").name]
	assert.Equal(t, sql.NullString{String: "0.0000000000000000000000000000000000000001", Valid: true}, adjacent.Width,
		"the server keeps bounds 1e-40 apart")
	single := facts[numericRangeProbeByName("single number at different scales").name]
	assert.Equal(t, sql.NullBool{Bool: true, Valid: true}, single.EqualBounds, "1.0 and 1.00 are equal bounds")
	assert.NotEqual(t, single.Lower, single.Upper, "the server keeps the scale of each bound")

	isNull := queryDateTable(t, db, "SELECT tag, amounts IS NULL FROM "+table)
	wantNull := map[string]any{numericRangeNullTag: true}
	for _, v := range numericRangeProbeValues {
		wantNull[v.name] = false
	}
	assert.Equal(t, wantNull, isNull, "only NULL is stored as NULL; the empty range is not")

	raw := queryDateTable(t, db, "SELECT tag, amounts FROM "+table)
	assert.Nil(t, raw[numericRangeNullTag], "lib/pq returns NULL as nil")
	for _, v := range numericRangeProbeValues {
		assert.Equal(t, []byte(v.text), raw[v.name], "%s: lib/pq returns the server's text as []byte", v.name)
	}
}

type numericRangeProbeRow struct {
	Tag      string
	Amounts  sqlext.ColumnValue[postgres.NumericRange]
	Plain    postgres.NumericRange
	PlainSet bool
	Text     sqlext.ColumnValue[postgres.NumericRange]
}

// The typed binders read a native numrange column and a numrange::text
// projection back into the NumericRange that was sent, with every digit and
// scale. BindNullableField tells NULL from the empty range, and BindField
// skips its setter for NULL only. Each destination starts with a stale value,
// which NULL must replace.
func TestPostgresNumericRangeRoundTrip(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createNumericRangeProbeTable(t, db)
	insertNumericRangeProbeValues(t, db, table)

	typed, err := sqlext.QueryContext(testContext(t), db, prepareStatement(t,
		"SELECT tag, amounts, amounts AS plain, amounts::text AS text FROM "+table+" ORDER BY tag"))
	require.NoError(t, err)
	defer func() { require.NoError(t, typed.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		typed,
		sqlext.BindField("tag", func(r *numericRangeProbeRow, v string) error { r.Tag = v; return nil }),
		sqlext.BindNullableField(numericRangeColumn, func(r *numericRangeProbeRow, v sqlext.ColumnValue[postgres.NumericRange]) error {
			r.Amounts = v
			return nil
		}),
		sqlext.BindField("plain", func(r *numericRangeProbeRow, v postgres.NumericRange) error {
			r.Plain = v
			r.PlainSet = true
			return nil
		}),
		sqlext.BindNullableField("text", func(r *numericRangeProbeRow, v sqlext.ColumnValue[postgres.NumericRange]) error {
			r.Text = v
			return nil
		}),
	)
	require.NoError(t, err)
	stale := sqlext.NewColumnValue(mustNumericRange(t, nincl("-1").bound(t), nil))
	got := map[string]numericRangeProbeRow{}
	for typed.Next() {
		record := numericRangeProbeRow{Amounts: stale, Text: stale}
		require.NoError(t, scanner.Scan(&record))
		got[record.Tag] = record
	}
	require.NoError(t, typed.Err())

	want := map[string]numericRangeProbeRow{numericRangeNullTag: {Tag: numericRangeNullTag}}
	for _, v := range numericRangeProbeValues {
		r := v.numericRange(t)
		want[v.name] = numericRangeProbeRow{Tag: v.name, Amounts: sqlext.NewColumnValue(r), Plain: r, PlainSet: true, Text: sqlext.NewColumnValue(r)}
	}
	assert.Equal(t, want, got)
	assert.True(t, got[numericRangeNullTag].Amounts.IsNull(), "SQL NULL is observed as NULL")
	assert.False(t, got[numericRangeNullTag].PlainSet, "BindField skips its setter for SQL NULL")
	empty := got[numericRangeProbeByName("the empty range").name]
	assert.False(t, empty.Amounts.IsNull(), "the empty range is not NULL")
	assert.True(t, empty.Amounts.Value().IsEmpty())
	assert.True(t, empty.PlainSet, "BindField calls its setter for the empty range")
	for _, name := range []string{"no lower bound, exclusive upper", "inclusive lower, no upper bound", "neither bound"} {
		r := got[name].Amounts.Value()
		_, hasLower := r.Lower()
		_, hasUpper := r.Upper()
		assert.Equal(t, numericRangeProbeByName(name).lower != nil, hasLower, name)
		assert.Equal(t, numericRangeProbeByName(name).upper != nil, hasUpper, name)
	}
}

// PostgreSQL keeps the bounds and flags of a numrange as given, except that
// bounds of equal value that are not both inclusive make the range empty and
// an omitted bound is always exclusive. It keeps the scale of each bound, but
// prints other spellings, such as leading zeros, a negative zero, an exponent
// or a + sign, the way numeric_out does, and reads white space, quotes and
// "EMPTY" loosely. Scan reads each result as the NumericRange
// NewNumericRange builds, and the server itself confirms that it equals the
// range DriverValue sends.
func TestPostgresNumericRangeServerNormalizes(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	tests := []struct {
		name string
		expr string
		want postgres.NumericRange
	}{
		{
			"inclusive equal bounds keep both scales", "'[1.0,1.00]'::numrange",
			numericRangeProbeByName("single number at different scales").numericRange(t),
		},
		{"equal bounds at different scales, exclusive upper", "numrange(1.0, 1.00, '[)')", postgres.NumericRange{}},
		{"equal bounds at different scales, exclusive lower", "'(1.0,1.00]'::numrange", postgres.NumericRange{}},
		{"exclusive equal precise bounds", "numrange(" + adjacentHighText + ", " + adjacentHighText + "000, '()')", postgres.NumericRange{}},
		{
			"exclusive precise bounds 1e-40 apart stay non-empty",
			"numrange(" + adjacentLowText + ", " + adjacentHighText + ", '()')",
			numericRangeProbeByName("adjacent, exclusive bounds").numericRange(t),
		},
		{"inclusive brackets, no bounds", "'[,]'::numrange", mustNumericRange(t, nil, nil)},
		{"NULL bound arguments", "numrange(NULL, NULL, '[]')", mustNumericRange(t, nil, nil)},
		{"inclusive bracket on an omitted upper bound", "'[1.5,]'::numrange", mustNumericRange(t, nincl("1.5").bound(t), nil)},
		{"inclusive bracket on an omitted lower bound", "'[,2.5]'::numrange", mustNumericRange(t, nil, nincl("2.5").bound(t))},
		{"EMPTY in capitals, read by the server", "'EMPTY'::numrange", postgres.NumericRange{}},
		{"white space and quoted bounds", `' ( "1.5" , 2.5 ] '::numrange`, mustNumericRange(t, nexcl("1.5").bound(t), nincl("2.5").bound(t))},
		{"leading zeros dropped, scale kept", "'[007.50,8)'::numrange", mustNumericRange(t, nincl("7.50").bound(t), nexcl("8").bound(t))},
		{"negative zero becomes zero in its scale", "'[-0.000,1)'::numrange", mustNumericRange(t, nincl("0.000").bound(t), nexcl("1").bound(t))},
		{"exponents and a plus sign", "'[+1.5e-3,1E2)'::numrange", mustNumericRange(t, nincl("0.0015").bound(t), nexcl("100").bound(t))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var native, text sqlext.ColumnValue[postgres.NumericRange]
			var equal bool
			row, err := sqlext.QueryRowContext(ctx, db, prepareStatement(t,
				"SELECT r, r::text, r = @want::numrange FROM (SELECT "+tt.expr+" AS r) AS s"),
				sqlext.BindParameterValue("want", sqlext.NewColumnValue(tt.want).DriverValue()))
			require.NoError(t, err)
			require.NoError(t, row.Scan(&native, &text, &equal))
			assert.Equal(t, sqlext.NewColumnValue(tt.want), native)
			assert.Equal(t, sqlext.NewColumnValue(tt.want), text)
			assert.True(t, equal, "the server compares the range to the one DriverValue sends")
		})
	}
}

// PostgreSQL's = compares numrange bounds by value, while Go's == compares
// the text of NumericRange bounds: ranges that differ only in the spelling of
// a bound are equal on the server and different in Go.
func TestPostgresNumericRangeEqualityIgnoresSpelling(t *testing.T) {
	db := openDisposablePostgres(t)
	pairs := [][2]postgres.NumericRange{
		{mustNumericRange(t, nincl(oneScale1Text).bound(t), nexcl("2").bound(t)), mustNumericRange(t, nincl(oneScale2Text).bound(t), nexcl("2.000").bound(t))},
		{mustNumericRange(t, nincl(oneScale1Text).bound(t), nincl(oneScale2Text).bound(t)), mustNumericRange(t, nincl(oneScale2Text).bound(t), nincl(oneScale1Text).bound(t))},
	}
	query := prepareStatement(t, "SELECT @a::numrange = @b::numrange")
	for _, pair := range pairs {
		a, b := sqlext.NewColumnValue(pair[0]), sqlext.NewColumnValue(pair[1])
		var equal bool
		row, err := sqlext.QueryRowContext(testContext(t), db, query,
			sqlext.BindParameterValue("a", a.DriverValue()), sqlext.BindParameterValue("b", b.DriverValue()))
		require.NoError(t, err)
		require.NoError(t, row.Scan(&equal))
		assert.True(t, equal, "%v = %v on the server", a.DriverValue(), b.DriverValue())
		assert.NotEqual(t, pair[0], pair[1], "%v and %v differ in Go", a.DriverValue(), b.DriverValue())
	}
}

// PostgreSQL rejects a lower bound greater than the upper bound, as
// NewNumericRange does, even by 1e-40 and whatever the flags.
func TestPostgresNumericRangeRejectsReversedBounds(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	for _, expr := range []string{
		"'[2,1]'::numrange",
		"numrange(" + adjacentHighText + ", " + adjacentLowText + ", '()')",
		"numrange(-" + adjacentLowText + ", -" + adjacentHighText + ", '[]')",
	} {
		var raw any
		err := db.QueryRowContext(ctx, "SELECT "+expr).Scan(&raw)
		var pqErr *pq.Error
		require.ErrorAs(t, err, &pqErr, expr)
		assert.Equal(t, pq.ErrorCode("22000"), pqErr.Code, "%s: data_exception", expr)
	}
}

// PostgreSQL accepts the numeric values Infinity, -Infinity and NaN as numrange
// bounds and keeps them apart from omitted bounds: lower_inf and upper_inf
// report false for them, and they keep their inclusive flag. lib/pq returns
// their text, which Scan rejects rather than reading as unbounded, clearing
// the earlier value.
func TestPostgresNumericRangeRejectsNonFiniteBounds(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	tests := []struct {
		expr               string
		text               string
		lowerInf, upperInf bool
	}{
		{"numrange('-Infinity', 'Infinity')", infiniteNumericRangeText, false, false},
		{"'[-Infinity,Infinity]'::numrange", "[-Infinity,Infinity]", false, false},
		{"numrange('-Infinity', 1.5)", "[-Infinity,1.5)", false, false},
		{"numrange(1.5, 'Infinity', '(]')", "(1.5,Infinity]", false, false},
		{"numrange(NULL, 'Infinity', '(]')", infiniteUpperNumericRangeText, true, false},
		{"numrange(1, 'NaN')", "[1,NaN)", false, false},
		{"'[NaN,NaN]'::numrange", nanNumericRangeText, false, false},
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
			value := sqlext.NewColumnValue(mustNumericRange(t, nil, nil))
			require.ErrorIs(t, value.Scan(raw), sqlext.ErrColumnType)
			assert.True(t, value.IsNull())
		})
	}
}

// RowScanner.Scan copies a record to its destination only when the whole row
// scans: a numrange with a non-finite bound, which ScanNumericRange rejects,
// fails the row with an error wrapping sqlext.ErrColumnType and leaves the
// record populated by the previous row unchanged.
func TestPostgresNumericRangeRowScannerKeepsRecordOnError(t *testing.T) {
	db := openDisposablePostgres(t)
	rows, err := sqlext.QueryContext(testContext(t), db, prepareStatement(t,
		"SELECT tag, amounts FROM (VALUES (1, 'finite', '[1.5,2.5)'::numrange), "+
			"(2, 'Infinity upper bound', numrange(1.5, 'Infinity')), (3, 'NaN upper bound', numrange(1.5, 'NaN'))) AS v(n, tag, amounts) ORDER BY n"))
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		rows,
		sqlext.BindField("tag", func(r *numericRangeProbeRow, v string) error { r.Tag = v; return nil }),
		sqlext.BindNullableField(numericRangeColumn, func(r *numericRangeProbeRow, v sqlext.ColumnValue[postgres.NumericRange]) error {
			r.Amounts = v
			return nil
		}),
	)
	require.NoError(t, err)

	var record numericRangeProbeRow
	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan(&record))
	want := numericRangeProbeRow{
		Tag:     "finite",
		Amounts: sqlext.NewColumnValue(mustNumericRange(t, nincl("1.5").bound(t), nexcl("2.5").bound(t))),
	}
	require.Equal(t, want, record)

	for _, tag := range []string{"Infinity upper bound", "NaN upper bound"} {
		require.True(t, rows.Next(), tag)
		err := scanner.Scan(&record)
		require.ErrorIs(t, err, sqlext.ErrColumnType, tag)
		assert.Contains(t, err.Error(), `column "amounts"`, tag)
		assert.Equal(t, want, record, "%s: a failed row leaves the record unchanged", tag)
	}
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}
