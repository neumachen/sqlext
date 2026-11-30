package postgres_test

import (
	"database/sql/driver"
	"testing"

	"github.com/google/uuid"
	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	textArrayColumn   = "tags"
	bigIntArrayColumn = "ids"
	uuidArrayColumn   = "refs"
)

// ColumnValue.Scan reads the text lib/pq returns for each array type, and
// DriverValue sends the same text back.
func TestColumnValueArrayScanAndDriverValue(t *testing.T) {
	for _, p := range textArrayProbeValues {
		assertArrayColumnValue(t, "text[] "+p.name, textArray(p), p.text)
	}
	for _, p := range bigIntArrayProbeValues {
		assertArrayColumnValue(t, "bigint[] "+p.name, bigIntArray(p), p.text)
	}
	for _, p := range uuidArrayProbeValues {
		assertArrayColumnValue(t, "uuid[] "+p.name, uuidArray(p), p.text)
	}
}

func assertArrayColumnValue[T postgres.TextArray | postgres.BigIntArray | postgres.UUIDArray](t *testing.T, name string, want T,
	text string,
) {
	t.Helper()
	for srcName, src := range arraySources(text, want) {
		value := sqlext.ColumnValue[T]{}
		require.NoError(t, value.Scan(src), "%s from %s", name, srcName)
		assert.Equal(t, sqlext.NewColumnValue(want), value, "%s from %s", name, srcName)
		assert.Equal(t, text, value.DriverValue(), "%s from %s", name, srcName)
	}
}

// Rejected array text clears an earlier value and returns ErrColumnType
// through ColumnValue too.
func TestColumnValueArrayScanRejects(t *testing.T) {
	for name, text := range textArrayRejects {
		value := sqlext.NewColumnValue(postgres.NewTextArray("stale"))
		err := value.Scan([]byte(text))
		require.ErrorIs(t, err, sqlext.ErrColumnType, name)
		assert.NotContains(t, err.Error(), arrayLeak, name)
		assert.Equal(t, sqlext.ColumnValue[postgres.TextArray]{}, value, "%s: a failed scan clears the earlier value", name)
	}
	for name, text := range bigIntArrayRejects {
		value := sqlext.NewColumnValue(postgres.NewBigIntArray(1))
		require.ErrorIs(t, value.Scan(text), sqlext.ErrColumnType, name)
		assert.True(t, value.IsNull(), name)
	}
	for name, text := range uuidArrayRejects {
		value := sqlext.NewColumnValue(postgres.NewUUIDArray(testUUID))
		require.ErrorIs(t, value.Scan(text), sqlext.ErrColumnType, name)
		assert.True(t, value.IsNull(), name)
	}
}

// SQL NULL, the empty array and an array of one NULL element are three
// different values: NULL is the zero ColumnValue and sends nil, the empty
// array is a present value without elements and sends "{}", and the NULL
// element is a present value with one element and sends "{NULL}".
func TestColumnValueArrayNullEmptyAndNullElement(t *testing.T) {
	sqlNull := sqlext.NewColumnValue(postgres.NewTextArray("stale"))
	require.NoError(t, sqlNull.Scan(nil))
	assert.True(t, sqlNull.IsNull())
	assert.Equal(t, sqlext.ColumnValue[postgres.TextArray]{}, sqlNull, "SQL NULL clears the earlier value")
	assert.Nil(t, sqlNull.DriverValue())

	var empty sqlext.ColumnValue[postgres.TextArray]
	require.NoError(t, empty.Scan([]byte(emptyArrayText)))
	assert.False(t, empty.IsNull())
	assert.Zero(t, empty.Value().Len())
	assert.Equal(t, sqlext.NewColumnValue(postgres.TextArray{}), empty)
	assert.Equal(t, emptyArrayText, empty.DriverValue())

	var nullElement sqlext.ColumnValue[postgres.TextArray]
	require.NoError(t, nullElement.Scan([]byte(nullElementArrayText)))
	assert.False(t, nullElement.IsNull())
	require.Equal(t, 1, nullElement.Value().Len())
	got, ok := nullElement.Value().At(0)
	assert.False(t, ok, "the element is NULL")
	assert.Empty(t, got)
	assert.Equal(t, nullElementArrayText, nullElement.DriverValue())

	assert.NotEqual(t, sqlNull, empty)
	assert.NotEqual(t, empty, nullElement)
	assert.NotEqual(t, sqlNull, nullElement)

	for name, value := range map[string]driver.Value{
		"bigint[] NULL": sqlext.ColumnValue[postgres.BigIntArray]{}.DriverValue(),
		"uuid[] NULL":   sqlext.ColumnValue[postgres.UUIDArray]{}.DriverValue(),
	} {
		assert.Nil(t, value, name)
	}
	assert.Equal(t, emptyArrayText, sqlext.NewColumnValue(postgres.BigIntArray{}).DriverValue())
	assert.Equal(t, emptyArrayText, sqlext.NewColumnValue(postgres.UUIDArray{}).DriverValue())
}

// The array types are distinct members of ColumnType: string, []byte and the
// other array bindings reject an array, and the array bindings reject the
// slices a caller might expect them to accept.
func TestColumnValueOtherTypesRejectArrays(t *testing.T) {
	text := postgres.NewTextArray("a")
	var str sqlext.ColumnValue[string]
	require.ErrorIs(t, str.Scan(text), sqlext.ErrColumnType)
	var raw sqlext.ColumnValue[[]byte]
	require.ErrorIs(t, raw.Scan(text), sqlext.ErrColumnType)
	var bigInts sqlext.ColumnValue[postgres.BigIntArray]
	require.ErrorIs(t, bigInts.Scan(text), sqlext.ErrColumnType)
	require.ErrorIs(t, bigInts.Scan([]int64{1}), sqlext.ErrColumnType)
	var uuids sqlext.ColumnValue[postgres.UUIDArray]
	require.ErrorIs(t, uuids.Scan(postgres.NewBigIntArray(1)), sqlext.ErrColumnType)
	require.ErrorIs(t, uuids.Scan([]uuid.UUID{testUUID}), sqlext.ErrColumnType)
	var texts sqlext.ColumnValue[postgres.TextArray]
	require.ErrorIs(t, texts.Scan([]string{"a"}), sqlext.ErrColumnType)
}

// The rows hold what lib/pq returns for array columns, text in a []byte, or
// nil for NULL; the text of an array::text projection in a string; and exact
// arrays. BindNullableColumn observes NULL, and BindColumn skips its setter
// for NULL only, not for the empty array.
func TestTypedRowArrayColumns(t *testing.T) {
	rows := scantest.OpenRows(t, &scantest.Fixture{
		Columns: []string{textArrayColumn, bigIntArrayColumn, uuidArrayColumn},
		Values: [][]driver.Value{
			{[]byte(`{a,NULL,""}`), []byte("{-9223372036854775808,NULL}"), []byte("{" + uuidText + "}")},
			{emptyArrayText, nil, emptyArrayText},
			{postgres.NewTextArray("x"), postgres.NewBigIntArray(7), nil},
		},
	})
	var tags postgres.TextArray
	tagCalls := 0
	var ids sqlext.ColumnValue[postgres.BigIntArray]
	var refs sqlext.ColumnValue[postgres.UUIDArray]
	bindings := []sqlext.ColumnScanner{
		sqlext.BindColumn(textArrayColumn, func(v postgres.TextArray) error { tags = v; tagCalls++; return nil }),
		sqlext.BindNullableColumn(bigIntArrayColumn, func(v sqlext.ColumnValue[postgres.BigIntArray]) error { ids = v; return nil }),
		sqlext.BindNullableColumn(uuidArrayColumn, func(v sqlext.ColumnValue[postgres.UUIDArray]) error { refs = v; return nil }),
	}

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, postgres.NewTextArrayWithNulls([]*string{elem("a"), nil, elem("")}), tags)
	assert.Equal(t, sqlext.NewColumnValue(postgres.NewBigIntArrayWithNulls([]*int64{elem(int64(-9223372036854775808)), nil})), ids)
	assert.Equal(t, sqlext.NewColumnValue(postgres.NewUUIDArray(testUUID)), refs)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, postgres.TextArray{}, tags)
	assert.Equal(t, 2, tagCalls, "BindColumn calls its setter for the empty array")
	assert.True(t, ids.IsNull(), "the nullable binding observes NULL")
	assert.Equal(t, sqlext.NewColumnValue(postgres.UUIDArray{}), refs, "the empty array is a value, not NULL")

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, postgres.NewTextArray("x"), tags)
	assert.Equal(t, sqlext.NewColumnValue(postgres.NewBigIntArray(7)), ids)
	assert.True(t, refs.IsNull())
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestTypedRowArrayErrorSkipsSetter(t *testing.T) {
	for name, src := range map[string]driver.Value{
		"two dimensions":   []byte("{{1,2},{3,4}}"),
		"lower bound 0":    []byte("[0:1]={1,2}"),
		"text elements":    []byte("{a,b}"),
		"above bigint":     []byte("{9223372036854775808}"),
		"blank array text": "",
		"int64 cell":       int64(7),
		"lower-case null":  []byte("{null}"),
	} {
		t.Run(name, func(t *testing.T) {
			rows := scantest.OpenRows(t, &scantest.Fixture{Columns: []string{bigIntArrayColumn}, Values: [][]driver.Value{{src}}})
			calls := 0
			bindings := []sqlext.ColumnScanner{
				sqlext.BindNullableColumn(bigIntArrayColumn, func(sqlext.ColumnValue[postgres.BigIntArray]) error { calls++; return nil }),
			}
			require.True(t, rows.Next())
			err := scanBindings(rows, bindings)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Contains(t, err.Error(), `column "ids"`)
			assert.Zero(t, calls)
		})
	}
}
