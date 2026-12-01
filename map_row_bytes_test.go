package sqlext_test

import (
	"database/sql/driver"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
)

const (
	nullColumn     = "null_value"
	typedNilColumn = "typed_nil"
	emptyColumn    = "empty"
)

// Only a nil driver value is SQL NULL: a typed nil or empty []byte is data and
// must reach the mapped row as a []byte, the empty one as non-nil. The rows
// are drained after mapping so that the fixture reuses its driver buffers for
// the second row; the mapped bytes must not change with them.
func TestMapKeepsByteValuesDistinctFromNull(t *testing.T) {
	fixture := func() *scantest.Fixture {
		return &scantest.Fixture{
			Columns: []string{nullColumn, typedNilColumn, emptyColumn, dataColumn},
			Values: [][]driver.Value{
				{nil, []byte(nil), []byte{}, []byte("abcd")},
				{nil, []byte(nil), []byte{}, []byte("wxyz")},
			},
		}
	}
	wantData := map[string][]string{
		"MapRow":  {"abcd"},
		"MapRows": {"abcd", "wxyz"},
	}

	for _, mapper := range mappers {
		t.Run(mapper.name, func(t *testing.T) {
			rows := scantest.OpenRows(t, fixture())

			mapped, err := mapper.run(rows)
			require.NoError(t, err)
			for rows.Next() {
				// Advance past the unread rows so the driver reuses its buffers.
			}
			require.NoError(t, rows.Err())

			want := wantData[mapper.name]
			require.Len(t, mapped, len(want))
			for i, row := range mapped {
				assertByteValues(t, row, want[i])
			}
		})
	}
}

func assertByteValues(t *testing.T, row sqlext.MappedRow, wantData string) {
	t.Helper()

	null, ok := row.Get(nullColumn)
	assert.True(t, ok, "a NULL column is present")
	assert.Nil(t, null)
	_, isBytes := null.([]byte)
	assert.False(t, isBytes, "SQL NULL maps to an untyped nil")

	typedNil, isBytes := row[typedNilColumn].([]byte)
	assert.True(t, isBytes, "a typed nil []byte is data, not NULL")
	assert.Nil(t, typedNil)

	empty, isBytes := row[emptyColumn].([]byte)
	assert.True(t, isBytes, "an empty []byte is data, not NULL")
	assert.NotNil(t, empty, "an empty []byte stays non-nil")
	assert.Empty(t, empty)

	assert.Equal(t, []byte(wantData), row[dataColumn], "the mapped row owns its bytes")
}
