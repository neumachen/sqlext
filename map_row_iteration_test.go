package sqlext_test

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
)

// MapRow advances rows once and leaves the rest to the caller: the second row
// stays readable, and the mapped bytes survive the fixture reusing its driver
// buffer for it.
func TestMapRowMapsOnlyTheNextRow(t *testing.T) {
	fixture := &scantest.Fixture{
		Columns: []string{idColumn, nameColumn, dataColumn},
		Values: [][]driver.Value{
			{int64(1), nil, []byte("first")},
			{int64(2), adaName, []byte("second")},
		},
	}
	rows := scantest.OpenRows(t, fixture)

	mapped, err := sqlext.MapRow(rows)

	require.NoError(t, err)
	assert.Equal(t, sqlext.MappedRow{idColumn: int64(1), nameColumn: nil, dataColumn: []byte("first")}, mapped)
	assert.Equal(t, 1, fixture.NextCalls, "MapRow must call Next once")
	assert.Zero(t, fixture.CloseCalls, "MapRow must not close rows")

	require.True(t, rows.Next(), "the caller can still read the next row")
	var id int64
	var name string
	var data []byte
	require.NoError(t, rows.Scan(&id, &name, &data))
	assert.Equal(t, int64(2), id)
	assert.Equal(t, []byte("first"), mapped[dataColumn], "the mapped row owns its bytes")
}

func TestMapRowWithoutRowsReturnsErrNoRows(t *testing.T) {
	fixture := &scantest.Fixture{Columns: []string{idColumn}}
	rows := scantest.OpenRows(t, fixture)

	mapped, err := sqlext.MapRow(rows)

	require.ErrorIs(t, err, sql.ErrNoRows)
	assert.Nil(t, mapped)
	assert.Equal(t, 1, fixture.NextCalls)
}

// A driver error from Next is reported through rows.Err; MapRow must return
// it rather than mistake the failed iteration for an empty result.
func TestMapRowReturnsIterationError(t *testing.T) {
	errIteration := errors.New("iteration failed")
	fixture := &scantest.Fixture{Columns: []string{idColumn}, IterationErr: errIteration}
	rows := scantest.OpenRows(t, fixture)

	mapped, err := sqlext.MapRow(rows)

	require.ErrorIs(t, err, errIteration)
	require.NotErrorIs(t, err, sql.ErrNoRows)
	assert.Nil(t, mapped)
	assert.Equal(t, 1, fixture.NextCalls)
}
