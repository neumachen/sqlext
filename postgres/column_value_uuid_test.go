package postgres_test

import (
	"database/sql/driver"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	uuidText    = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	nilUUIDText = "00000000-0000-0000-0000-000000000000"
	uuidColumn  = "ref"
)

var testUUID = uuid.MustParse(uuidText)

func TestColumnValueUUIDScanAccepts(t *testing.T) {
	tests := []struct {
		name string
		src  any
		want uuid.UUID
	}{
		{"exact", testUUID, testUUID},
		{"text string", uuidText, testUUID},
		{"text bytes", []byte(uuidText), testUUID},
		{"upper-case string", strings.ToUpper(uuidText), testUUID},
		{"urn string", "urn:uuid:" + uuidText, testUUID},
		{"hex without hyphens", strings.ReplaceAll(uuidText, "-", ""), testUUID},
		{"exact nil UUID", uuid.Nil, uuid.Nil},
		{"nil UUID string", nilUUIDText, uuid.Nil},
		{"nil UUID bytes", []byte(nilUUIDText), uuid.Nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(uuid.New())
			require.NoError(t, value.Scan(tt.src))
			assert.False(t, value.IsNull(), "the all-zero UUID is a value, not NULL")
			assert.Equal(t, tt.want, value.Value())
			assert.Equal(t, sqlext.NewColumnValue(tt.want), value)
		})
	}
}

// Only a nil source is SQL NULL. Every rejected source clears the earlier
// value, and no error quotes the rejected text.
func TestColumnValueUUIDScanRejects(t *testing.T) {
	raw := testUUID
	tests := []struct {
		name string
		src  any
		text string
	}{
		{"empty string", "", ""},
		{"empty bytes", []byte{}, ""},
		{"typed nil bytes", []byte(nil), ""},
		{"malformed string", "6ba7b810-9dad-11d1-80b4-00c04fd430cz", "00c04fd430cz"},
		{"malformed bytes", []byte("not-a-uuid-secret"), "not-a-uuid-secret"},
		{"truncated string", uuidText[:35], uuidText[:35]},
		{"bad urn prefix", "urx:uuid:" + uuidText, "urx:uuid:"},
		{"raw 16 bytes", raw[:], ""},
		{"int64 source", int64(1), ""},
		{"bool", true, ""},
		{"array", [16]byte(testUUID), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(testUUID)
			err := value.Scan(tt.src)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, sqlext.ColumnValue[uuid.UUID]{}, value, "a failed scan clears the earlier value")
			if tt.text != "" {
				assert.NotContains(t, err.Error(), tt.text, "errors must not quote the value")
			}
		})
	}
}

// uuid.Parse in google/uuid v1.3.0 skips the first byte of 38-byte text and
// ignores the last, so only Scan's own check keeps it from accepting other
// delimiters as braces.
func TestColumnValueUUIDBracedFormNeedsBraces(t *testing.T) {
	for _, text := range []string{"{" + uuidText + "}", "{" + strings.ToUpper(uuidText) + "}"} {
		assert.Equal(t, sqlext.NewColumnValue(testUUID), scannedUUID(t, text), text)
		assert.Equal(t, sqlext.NewColumnValue(testUUID), scannedUUID(t, []byte(text)), text)
	}
	for _, text := range []string{
		"x" + uuidText + "y",
		"(" + uuidText + ")",
		"}" + uuidText + "{",
		"{" + uuidText + "y",
		"x" + uuidText + "}",
		"{" + uuidText + " ",
	} {
		for _, src := range []any{text, []byte(text)} {
			value := sqlext.NewColumnValue(testUUID)
			err := value.Scan(src)
			require.ErrorIs(t, err, sqlext.ErrColumnType, "%q as %T", text, src)
			assert.Equal(t, sqlext.ColumnValue[uuid.UUID]{}, value, "%q as %T", text, src)
			assert.NotContains(t, err.Error(), uuidText, "errors must not quote the value")
		}
	}
}

func TestColumnValueUUIDNullAndNilUUID(t *testing.T) {
	value := sqlext.NewColumnValue(testUUID)
	require.NoError(t, value.Scan(nil))
	assert.True(t, value.IsNull())
	assert.Equal(t, sqlext.ColumnValue[uuid.UUID]{}, value, "SQL NULL clears the earlier value")
	assert.Equal(t, uuid.Nil, value.Value(), "Value of NULL is the zero UUID; IsNull tells them apart")

	zero := sqlext.NewColumnValue(uuid.Nil)
	assert.False(t, zero.IsNull())
	assert.NotEqual(t, sqlext.ColumnValue[uuid.UUID]{}, zero)
}

func scannedUUID(t *testing.T, src any) sqlext.ColumnValue[uuid.UUID] {
	t.Helper()
	var value sqlext.ColumnValue[uuid.UUID]
	require.NoError(t, value.Scan(src))
	return value
}

// The rows hold what lib/pq returns for a uuid column: text in a []byte, or
// nil for NULL. The string row stands in for drivers that return text as a
// string.
func TestTypedRowUUIDColumns(t *testing.T) {
	rows := scantest.OpenRows(t, &scantest.Fixture{
		Columns: []string{idColumn, uuidColumn},
		Values: [][]driver.Value{
			{[]byte(uuidText), []byte(uuidText)},
			{nilUUIDText, nilUUIDText},
			{testUUID, nil},
		},
	})
	var id uuid.UUID
	var ref sqlext.ColumnValue[uuid.UUID]
	bindings := []sqlext.ColumnScanner{
		sqlext.BindColumn(idColumn, func(v uuid.UUID) error { id = v; return nil }),
		sqlext.BindNullableColumn(uuidColumn, func(v sqlext.ColumnValue[uuid.UUID]) error { ref = v; return nil }),
	}

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, testUUID, id)
	assert.Equal(t, sqlext.NewColumnValue(testUUID), ref)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, uuid.Nil, id)
	assert.Equal(t, sqlext.NewColumnValue(uuid.Nil), ref, "the all-zero UUID is not NULL")

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, testUUID, id)
	assert.True(t, ref.IsNull(), "the nullable binding observes NULL")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestTypedRowUUIDErrorSkipsSetter(t *testing.T) {
	raw := testUUID
	for name, src := range map[string]driver.Value{
		"raw 16 bytes":   raw[:],
		"malformed text": []byte("not-a-uuid"),
		"empty text":     "",
		"int64 source":   int64(7),
	} {
		t.Run(name, func(t *testing.T) {
			rows := scantest.OpenRows(t, &scantest.Fixture{Columns: []string{uuidColumn}, Values: [][]driver.Value{{src}}})
			calls := 0
			bindings := []sqlext.ColumnScanner{
				sqlext.BindNullableColumn(uuidColumn, func(sqlext.ColumnValue[uuid.UUID]) error { calls++; return nil }),
			}
			require.True(t, rows.Next())
			err := scanBindings(rows, bindings)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Contains(t, err.Error(), `column "ref"`)
			assert.Zero(t, calls)
		})
	}
}
