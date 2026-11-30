//go:build integration && pgfixtures

package sqlext

import (
	"context"
	"testing"

	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestMapRow(t *testing.T) {
	t.Parallel()

	db := ConnectToDatabase(t)
	defer CloseDB(t, db)

	preparedStatement, err := PrepareStatement(
		insertTestingDataTypeQuery,
	)
	require.NoError(t, err)
	require.NotNil(t, preparedStatement)

	testData := NewFakeTestingDataType(t)

	result, execErr := ExecContext(
		context.Background(),
		db,
		preparedStatement,
		testData.ParameterValues()...,
	)
	require.NoError(t, execErr)
	require.NotNil(t, result)
	rowsAffected, rowErr := result.RowsAffected()
	require.NoError(t, rowErr)
	require.Equal(t, int64(1), rowsAffected)

	preparedStatement, err = PrepareStatement(selectTestingDataTypeQuery)
	require.NoError(t, err)
	require.NotNil(t, preparedStatement)

	rows, err := QueryContext(
		context.TODO(),
		db,
		preparedStatement,
		BindParameterValue("uuids", pq.Array([]string{testData.UUID})),
	)
	require.NoError(t, err)
	require.NotNil(t, rows)
	mappedRow, err := MapRow(rows)
	require.NoError(t, rows.Close())
	require.NoError(t, err)
	require.NotNil(t, mappedRow)
	require.ElementsMatch(t, testingDataTypeColumns(), mappedRow.Columns())
}
