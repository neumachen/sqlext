package sqlext_test

import (
	"encoding/json"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assertRawBytes compares exact bytes: these tests check which bytes a
// json.RawMessage holds, which assert.JSONEq would not tell apart.
func assertRawBytes(t *testing.T, want string, got json.RawMessage, msgAndArgs ...any) {
	t.Helper()
	assert.Equal(t, want, string(got), msgAndArgs...)
}

func TestColumnValueRawMessageScanIsExact(t *testing.T) {
	var value sqlext.ColumnValue[json.RawMessage]
	require.NoError(t, value.Scan(json.RawMessage(`{"a":1}`)))
	assert.False(t, value.IsNull())
	assertRawBytes(t, `{"a":1}`, value.Value())
	assert.IsType(t, json.RawMessage(nil), value.Value())

	for name, src := range map[string]any{
		"[]byte source": []byte(`{"a":1}`),
		"string source": `{"a":1}`,
	} {
		t.Run(name, func(t *testing.T) {
			value := sqlext.NewColumnValue(json.RawMessage(`"previous"`))
			err := value.Scan(src)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.True(t, value.IsNull(), "a failed scan clears the earlier value")
		})
	}

	bytesValue := sqlext.NewColumnValue([]byte("previous"))
	err := bytesValue.Scan(json.RawMessage(`{}`))
	require.ErrorIs(t, err, sqlext.ErrColumnType, "[]byte does not accept json.RawMessage")
	assert.True(t, bytesValue.IsNull())
}

func TestColumnValueRawMessageOwnsBytes(t *testing.T) {
	src := json.RawMessage(`[1]`)
	var value sqlext.ColumnValue[json.RawMessage]
	require.NoError(t, value.Scan(src))
	src[1] = '2'
	assertRawBytes(t, `[1]`, value.Value())
}

func TestColumnValueRawMessageTypedNilIsValid(t *testing.T) {
	value := sqlext.NewColumnValue(json.RawMessage(`"previous"`))
	require.NoError(t, value.Scan(json.RawMessage(nil)))
	assert.False(t, value.IsNull())
	assert.Nil(t, value.Value())
	assert.NotEqual(t, sqlext.ColumnValue[json.RawMessage]{}, value)

	require.NoError(t, value.Scan(nil))
	assert.Equal(t, sqlext.ColumnValue[json.RawMessage]{}, value, "SQL NULL")
}

func TestNewColumnValueRawMessageSharesBytes(t *testing.T) {
	src := json.RawMessage(`[1]`)
	value := sqlext.NewColumnValue(src)
	src[1] = '2'
	assertRawBytes(t, `[2]`, value.Value(), "NewColumnValue does not copy bytes")
}
