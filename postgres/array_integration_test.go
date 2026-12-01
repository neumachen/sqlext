//go:build integration

package postgres_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// arrayNullTag tags the probe row that holds SQL NULL.
	arrayNullTag = "null array"
	// The element types of the arrays, as SQL names them.
	textSQLType   = "text"
	bigIntSQLType = "bigint"
	uuidSQLType   = "uuid"
)

// arrayType is the integration case for one array type: its probes, how a
// probe builds the array, and how to read one element on the server without
// array text. elemExpr is a SQL expression of the unnested element elem whose
// lib/pq value serverElem returns for an expected element: text as a string,
// bigint as an int64, and uuid as its 16 bytes from uuid_send.
type arrayType[E any, A postgres.TextArray | postgres.BigIntArray | postgres.UUIDArray] struct {
	sqlType    string
	probes     []arrayProbe[E]
	build      func(arrayProbe[E]) A
	elemExpr   string
	serverElem func(E) any
}

var (
	textArrayType = arrayType[string, postgres.TextArray]{
		sqlType: textSQLType, probes: textArrayProbeValues, build: textArray,
		elemExpr: "elem", serverElem: func(s string) any { return s },
	}
	bigIntArrayType = arrayType[int64, postgres.BigIntArray]{
		sqlType: bigIntSQLType, probes: bigIntArrayProbeValues, build: bigIntArray,
		elemExpr: "elem", serverElem: func(n int64) any { return n },
	}
	uuidArrayType = arrayType[uuid.UUID, postgres.UUIDArray]{
		sqlType: uuidSQLType, probes: uuidArrayProbeValues, build: uuidArray,
		elemExpr: "uuid_send(elem)", serverElem: func(id uuid.UUID) any { return id[:] },
	}
)

// arrayFacts is an array as the server describes it with its own array
// functions, apart from array text: whether it is NULL, its dimensions, the
// bounds of its first dimension, its number of elements, and its elements in
// order, nil for a NULL element.
type arrayFacts struct {
	IsNull       bool
	Dims         sql.NullInt64
	Lower, Upper sql.NullInt64
	Cardinality  sql.NullInt64
	Elems        []any
}

// facts returns what the server should report for p. PostgreSQL stores an
// array without elements with no dimensions, so its dimensions and bounds are
// NULL while its cardinality is 0.
func (c arrayType[E, A]) facts(p arrayProbe[E]) arrayFacts {
	n := int64(len(p.elems))
	if n == 0 {
		return arrayFacts{Cardinality: sql.NullInt64{Valid: true}, Elems: []any{}}
	}
	f := arrayFacts{
		Dims:        sql.NullInt64{Int64: 1, Valid: true},
		Lower:       sql.NullInt64{Int64: 1, Valid: true},
		Upper:       sql.NullInt64{Int64: n, Valid: true},
		Cardinality: sql.NullInt64{Int64: n, Valid: true},
		Elems:       make([]any, n),
	}
	for i, e := range p.elems {
		if e != nil {
			f.Elems[i] = c.serverElem(*e)
		}
	}
	return f
}

// createTable creates a probe table with the prefix that
// sqlext.OpenDisposablePostgres accepts and inserts every probe as the text
// DriverValue returns, through the named parameter cast @a::<type>[], and one
// SQL NULL.
func (c arrayType[E, A]) createTable(t *testing.T, db *sql.DB) string {
	t.Helper()
	table := fmt.Sprintf("sqlext_exec_it_%s_array_%d", c.sqlType, time.Now().UnixNano())
	_, err := db.ExecContext(testContext(t), "CREATE TABLE "+table+" (tag text PRIMARY KEY, a "+c.sqlType+"[])")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, dropErr := db.ExecContext(context.Background(), "DROP TABLE "+table)
		assert.NoError(t, dropErr)
	})
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, a) VALUES (@tag, @a::"+c.sqlType+"[])")
	for _, p := range c.probes {
		_, err = sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", p.name),
			sqlext.BindParameterValue("a", sqlext.NewColumnValue(c.build(p)).DriverValue()))
		require.NoError(t, err, p.name)
	}
	_, err = sqlext.ExecContext(testContext(t), db, insert, sqlext.BindParameterValue("tag", arrayNullTag),
		sqlext.BindParameterValue("a", sqlext.ColumnValue[A]{}.DriverValue()))
	require.NoError(t, err)
	return table
}

// serverFacts reads the facts of every row of table from the server.
func (c arrayType[E, A]) serverFacts(t *testing.T, db *sql.DB, table string) map[string]arrayFacts {
	t.Helper()
	rows, err := sqlext.QueryContext(testContext(t), db, prepareStatement(t,
		"SELECT tag, a IS NULL, array_ndims(a), array_lower(a, 1), array_upper(a, 1), cardinality(a) FROM "+table))
	require.NoError(t, err)
	got := map[string]arrayFacts{}
	for rows.Next() {
		var tag string
		var f arrayFacts
		require.NoError(t, rows.Scan(&tag, &f.IsNull, &f.Dims, &f.Lower, &f.Upper, &f.Cardinality))
		if !f.IsNull {
			f.Elems = []any{}
		}
		got[tag] = f
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())

	elems, err := sqlext.QueryContext(testContext(t), db, prepareStatement(t, "SELECT tag, ord, elem IS NULL, "+c.elemExpr+
		" FROM "+table+", unnest(a) WITH ORDINALITY AS u(elem, ord) ORDER BY tag, ord"))
	require.NoError(t, err)
	defer func() { require.NoError(t, elems.Close()) }()
	for elems.Next() {
		var tag string
		var ord int64
		var isNull bool
		var value any
		require.NoError(t, elems.Scan(&tag, &ord, &isNull, &value))
		f := got[tag]
		require.Equal(t, int64(len(f.Elems)+1), ord, "%s: elements in order", tag)
		assert.Equal(t, isNull, value == nil, "%s: element %d", tag, ord)
		f.Elems = append(f.Elems, value)
		got[tag] = f
	}
	require.NoError(t, elems.Err())
	return got
}

// The server stores the array DriverValue sends, checked with its own array
// functions and with elements read without array text: one dimension with a
// lower bound of 1, every element exactly as sent, NULL elements apart from
// empty strings, "NULL", 0 and uuid.Nil, no dimensions for the empty array,
// and SQL NULL apart from all of them. lib/pq returns the column as text in a
// []byte, or nil for NULL, and the server prints exactly the text DriverValue
// sends, which Scan reads back.
func TestPostgresArraysStoreArgument(t *testing.T) {
	db := openDisposablePostgres(t)
	t.Run("text[]", func(t *testing.T) { assertArrayStoresArgument(t, db, textArrayType) })
	t.Run("bigint[]", func(t *testing.T) { assertArrayStoresArgument(t, db, bigIntArrayType) })
	t.Run("uuid[]", func(t *testing.T) { assertArrayStoresArgument(t, db, uuidArrayType) })
}

func assertArrayStoresArgument[E any, A postgres.TextArray | postgres.BigIntArray | postgres.UUIDArray](t *testing.T, db *sql.DB,
	c arrayType[E, A],
) {
	table := c.createTable(t, db)

	want := map[string]arrayFacts{arrayNullTag: {IsNull: true}}
	for _, p := range c.probes {
		want[p.name] = c.facts(p)
	}
	assert.Equal(t, want, c.serverFacts(t, db, table))

	raw := queryDateTable(t, db, "SELECT tag, a FROM "+table)
	assert.Nil(t, raw[arrayNullTag], "lib/pq returns NULL as nil")
	for _, p := range c.probes {
		assert.Equal(t, []byte(p.text), raw[p.name], "%s: lib/pq returns the server's array text as []byte", p.name)
		sent := sqlext.NewColumnValue(c.build(p)).DriverValue()
		assert.Equal(t, sent, string(assertBytes(t, raw[p.name])), "%s: the server prints exactly the text DriverValue sends", p.name)
	}
	projected := queryDateTable(t, db, "SELECT tag, a::text FROM "+table)
	for _, p := range c.probes {
		assert.Equal(t, p.text, projected[p.name], "%s: lib/pq returns an array::text projection as a string", p.name)
	}
}

// assertBytes returns raw as the []byte lib/pq returns for an array column.
func assertBytes(t *testing.T, raw any) []byte {
	t.Helper()
	b, ok := raw.([]byte)
	assert.True(t, ok, "lib/pq returns %T, want []byte", raw)
	return b
}

type arrayProbeRow[A postgres.TextArray | postgres.BigIntArray | postgres.UUIDArray] struct {
	Tag      string
	Native   sqlext.ColumnValue[A]
	Plain    A
	PlainSet bool
	Text     sqlext.ColumnValue[A]
}

// The typed binders read a native array column and an array::text projection
// back into the array that was sent. BindNullableField tells SQL NULL from the
// empty array and from an array of NULL elements, and BindField skips its
// setter for SQL NULL only.
func TestPostgresArraysRoundTrip(t *testing.T) {
	db := openDisposablePostgres(t)
	t.Run("text[]", func(t *testing.T) { assertArrayRoundTrip(t, db, textArrayType) })
	t.Run("bigint[]", func(t *testing.T) { assertArrayRoundTrip(t, db, bigIntArrayType) })
	t.Run("uuid[]", func(t *testing.T) { assertArrayRoundTrip(t, db, uuidArrayType) })
}

func assertArrayRoundTrip[E any, A postgres.TextArray | postgres.BigIntArray | postgres.UUIDArray](t *testing.T, db *sql.DB,
	c arrayType[E, A],
) {
	table := c.createTable(t, db)
	rows, err := sqlext.QueryContext(testContext(t), db, prepareStatement(t,
		"SELECT tag, a AS native, a AS plain, a::text AS text FROM "+table))
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		rows,
		sqlext.BindField("tag", func(r *arrayProbeRow[A], v string) error { r.Tag = v; return nil }),
		sqlext.BindNullableField("native", func(r *arrayProbeRow[A], v sqlext.ColumnValue[A]) error { r.Native = v; return nil }),
		sqlext.BindField("plain", func(r *arrayProbeRow[A], v A) error { r.Plain = v; r.PlainSet = true; return nil }),
		sqlext.BindNullableField("text", func(r *arrayProbeRow[A], v sqlext.ColumnValue[A]) error { r.Text = v; return nil }),
	)
	require.NoError(t, err)
	got := map[string]arrayProbeRow[A]{}
	for rows.Next() {
		var record arrayProbeRow[A]
		require.NoError(t, scanner.Scan(&record))
		got[record.Tag] = record
	}
	require.NoError(t, rows.Err())

	want := map[string]arrayProbeRow[A]{arrayNullTag: {Tag: arrayNullTag}}
	for _, p := range c.probes {
		a := c.build(p)
		want[p.name] = arrayProbeRow[A]{Tag: p.name, Native: sqlext.NewColumnValue(a), Plain: a, PlainSet: true, Text: sqlext.NewColumnValue(a)}
	}
	assert.Equal(t, want, got)
	assert.True(t, got[arrayNullTag].Native.IsNull(), "SQL NULL is observed as NULL")
	assert.False(t, got[arrayNullTag].PlainSet, "BindField skips its setter for SQL NULL")
	empty := got[emptyArrayProbeName]
	assert.False(t, empty.Native.IsNull(), "the empty array is not NULL")
	assert.True(t, empty.PlainSet, "BindField calls its setter for the empty array")
}

// Arrays the server builds itself, including from input text that PostgreSQL
// accepts but never prints, scan to the expected array, and the server
// confirms that each equals the array DriverValue sends for it.
func TestPostgresArraysFromServerExpressions(t *testing.T) {
	db := openDisposablePostgres(t)
	minMax := postgres.NewBigIntArray(-9223372036854775808, 9223372036854775807)
	tests := []struct {
		name string
		expr string
		want any
	}{
		{
			"text constructor with NULL", "ARRAY['a', NULL, '', 'NULL', 'a,b', ' ', '\\']",
			postgres.NewTextArrayWithNulls([]*string{elem("a"), nil, elem(""), elem("NULL"), elem("a,b"), elem(" "), elem(`\`)}),
		},
		{
			"text input with spaces and lower-case null", `'{ a , "b c" ,null,"null", "" }'::text[]`,
			postgres.NewTextArrayWithNulls([]*string{elem("a"), elem("b c"), nil, elem("null"), elem("")}),
		},
		{"text input with escapes", `'{\a,"\"q\"", "\\"}'::text[]`, postgres.NewTextArray("a", `"q"`, `\`)},
		{"varchar array", "ARRAY['x', 'y z']::varchar[]", postgres.NewTextArray("x", "y z")},
		{"empty text array", "'{}'::text[]", postgres.TextArray{}},
		{"empty text constructor", "ARRAY[]::text[]", postgres.TextArray{}},
		{"bigint bounds from text", "'{-9223372036854775808,9223372036854775807}'::bigint[]", minMax},
		{"bigint bounds from functions", "ARRAY[(-9223372036854775807 - 1)::bigint, 9223372036854775807::bigint]", minMax},
		{
			"bigint input with sign and zeros", "'{+1, 007, -0, NULL}'::bigint[]",
			postgres.NewBigIntArrayWithNulls([]*int64{elem(int64(1)), elem(int64(7)), elem(int64(0)), nil}),
		},
		{"integer array", "ARRAY[1, -2]::integer[]", postgres.NewBigIntArray(1, -2)},
		{"empty bigint array", "ARRAY[]::bigint[]", postgres.BigIntArray{}},
		{
			"uuid input forms", "ARRAY['" + "6BA7B810-9DAD-11D1-80B4-00C04FD430C8', '6ba7b8109dad11d180b400c04fd430c8', NULL]::uuid[]",
			postgres.NewUUIDArrayWithNulls([]*uuid.UUID{elem(testUUID), elem(testUUID), nil}),
		},
		{
			"nil and max uuid", "ARRAY['" + nilUUIDText + "', '" + maxUUIDText + "']::uuid[]",
			postgres.NewUUIDArray(uuid.Nil, uuid.MustParse(maxUUIDText)),
		},
		{"empty uuid array", "'{}'::uuid[]", postgres.UUIDArray{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			switch want := tt.want.(type) {
			case postgres.TextArray:
				assertServerArray(t, db, tt.expr, textSQLType, want)
			case postgres.BigIntArray:
				assertServerArray(t, db, tt.expr, bigIntSQLType, want)
			case postgres.UUIDArray:
				assertServerArray(t, db, tt.expr, uuidSQLType, want)
			}
		})
	}
}

func assertServerArray[A postgres.TextArray | postgres.BigIntArray | postgres.UUIDArray](t *testing.T, db *sql.DB, expr, sqlType string,
	want A,
) {
	t.Helper()
	var native, text sqlext.ColumnValue[A]
	var equal bool
	row, err := sqlext.QueryRowContext(testContext(t), db, prepareStatement(t,
		"SELECT r, r::text, r::"+sqlType+"[] = @want::"+sqlType+"[] FROM (SELECT "+expr+" AS r) AS s"),
		sqlext.BindParameterValue("want", sqlext.NewColumnValue(want).DriverValue()))
	require.NoError(t, err)
	require.NoError(t, row.Scan(&native, &text, &equal))
	assert.Equal(t, sqlext.NewColumnValue(want), native)
	assert.Equal(t, sqlext.NewColumnValue(want), text)
	assert.True(t, equal, "the server compares the array to the one DriverValue sends")
}

// PostgreSQL prints a dimension decoration for an array whose lower bound is
// not 1, and nested braces for more than one dimension. The arrays hold no
// other wrong values, so Scan rejects them for their shape alone rather than
// flattening or renumbering them, and the server confirms that shape.
func TestPostgresArraysRejectOtherShapes(t *testing.T) {
	db := openDisposablePostgres(t)
	tests := []struct {
		name, expr, sqlType, text string
		dims, lower               int64
	}{
		{"text lower bound 0", "'[0:1]={a,b}'::text[]", textSQLType, "[0:1]={a,b}", 1, 0},
		{"text two dimensions", "ARRAY[['a','b'],['c','d']]", textSQLType, "{{a,b},{c,d}}", 2, 1},
		{"bigint lower bound 5", "array_fill(7::bigint, ARRAY[1], ARRAY[5])", bigIntSQLType, "[5:5]={7}", 1, 5},
		{"bigint negative lower bound", "'[-1:0]={1,2}'::bigint[]", bigIntSQLType, "[-1:0]={1,2}", 1, -1},
		{"bigint two dimensions", "ARRAY[[1,2],[3,4]]::bigint[]", bigIntSQLType, "{{1,2},{3,4}}", 2, 1},
		{"bigint one by one", "ARRAY[[1]]::bigint[]", bigIntSQLType, "{{1}}", 2, 1},
		{"uuid lower bound 2", "'[2:2]={" + uuidText + "}'::uuid[]", uuidSQLType, "[2:2]={" + uuidText + "}", 1, 2},
		{"uuid two dimensions", "ARRAY[['" + uuidText + "'::uuid]]", uuidSQLType, "{{" + uuidText + "}}", 2, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var raw any
			var dims, lower int64
			require.NoError(t, db.QueryRowContext(testContext(t),
				"SELECT r, array_ndims(r), array_lower(r, 1) FROM (SELECT "+tt.expr+" AS r) AS s").Scan(&raw, &dims, &lower))
			assert.Equal(t, []byte(tt.text), raw)
			assert.Equal(t, tt.dims, dims)
			assert.Equal(t, tt.lower, lower)

			var err error
			switch tt.sqlType {
			case textSQLType:
				var v sqlext.ColumnValue[postgres.TextArray]
				err = v.Scan(raw)
			case bigIntSQLType:
				var v sqlext.ColumnValue[postgres.BigIntArray]
				err = v.Scan(raw)
			case uuidSQLType:
				var v sqlext.ColumnValue[postgres.UUIDArray]
				err = v.Scan(raw)
			}
			require.ErrorIs(t, err, sqlext.ErrColumnType)
		})
	}
}
