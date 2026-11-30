//go:build integration && pgfixtures

package sqlext

// Database-backed tests that need the legacy fixtures in .dev/migrations
// (PostGIS, the customer tables and the create_customer function). They run
// only with -tags "integration pgfixtures" against a disposable server, such as
// one started by .dev/test-postgres.sh up --fixtures.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jaswdr/faker"
	"github.com/stretchr/testify/require"
)

func TestExecContextPostgres(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		assertion func(*testing.T, string)
	}{
		{
			name: "Insert and delete records with the expected affected rows",
			assertion: func(t *testing.T, desc string) {
				db := ConnectToDatabase(t)
				defer CloseDB(t, db)

				fake := faker.New()
				genUUID := uuid.New()

				setters := []BindParameterValueFunc{
					BindParameterValue("uuid", genUUID.String()),
					BindParameterValue("word", fake.Lorem().Text(10)),
					BindParameterValue("paragraph", fake.Lorem().Text(1000)),
					BindParameterValue("metadata", []byte(`{"test": "foo"}`)),
					BindParameterValue("created_at", time.Now().UTC()),
				}

				preparedStatement, err := PrepareStatement(insertTestingDataTypeQuery)
				require.NoError(t, err, desc)

				result, err := ExecContext(
					context.Background(),
					db,
					preparedStatement,
					setters...,
				)
				require.NoError(t, err, desc)
				affectedRows, err := result.RowsAffected()
				require.NoError(t, err, desc)
				require.Equal(t, int64(1), affectedRows)

				preparedStatement, err = PrepareStatement(deleteTestingDataTypeQuery)
				require.NoError(t, err, desc)
				result, err = ExecContext(
					context.Background(),
					db,
					preparedStatement,
					BindParameterValue("uuid", genUUID.String()),
				)
				require.NoError(t, err, desc)
				require.NotNil(t, result, desc)
				affectedRows, err = result.RowsAffected()
				require.NoError(t, err, desc)
				require.Equal(t, int64(1), affectedRows)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			test.assertion(t, test.name)
		})
	}
}

func TestQueryContextPostgres(t *testing.T) {
	t.Parallel()

	tests := []struct {
		desc      string
		assertion func(*testing.T, string)
	}{
		{
			desc: "Create a customer and map the returned rows",
			assertion: func(t *testing.T, desc string) {
				db := ConnectToDatabase(t)
				defer CloseDB(t, db)

				fakeCustomer := NewFakeCustomerData(t)

				preparedStatement, err := PrepareStatement(createCustomerQuery)
				require.NoError(t, err, "failed to convert to positional params")

				rows, err := QueryContext(
					context.TODO(),
					db,
					preparedStatement,
					fakeCustomer.ParameterValues(t)...,
				)
				require.NoError(t, err, desc)
				require.NotNil(t, rows)
				mappedRows, err := MapRows(rows)
				require.NoError(t, err, desc)
				require.NotNil(t, mappedRows)
				require.Len(t, mappedRows, 1)

				customerID, ok := mappedRows[0]["customer_id"]
				require.True(t, ok)
				require.NotEmpty(t, customerID)

				DeleteRecords(
					t,
					db,
					1,
					deleteCustomerQuery,
					BindParameterValue("customer_id", customerID),
					BindParameterValue("email_address", fakeCustomer.ContactInfo.EmailAddress),
				)
			},
		},
		{
			desc: "Query for records without any parameters",
			assertion: func(t *testing.T, desc string) {
				db := ConnectToDatabase(t)
				defer CloseDB(t, db)
				// The query must return at least one customer; create one
				// instead of relying on data left by other tests.
				CreateNewCustomerForTesting(t)

				preparedStatement, err := PrepareStatement(selectCustomerQuery)
				require.NoError(t, err, desc)
				rows, err := QueryContext(
					context.TODO(),
					db,
					preparedStatement,
					nil,
				)
				require.NoError(t, err, desc)
				require.NotNil(t, rows)

				// Assert that the returned rows contain the expected data
				mappedRows, err := MapRows(rows)
				require.NoError(t, err, desc)
				require.NotNil(t, mappedRows)
				require.NotEmpty(t, mappedRows, "expected at least one customer record to be returned")

				// Assert the specific values in the first returned row
				firstRow := mappedRows[0]
				require.NotEmpty(t, firstRow["customer_id"], "customer_id should not be empty")
				require.NotEmpty(t, firstRow["last_name"], "last_name should not be empty")
				require.NotEmpty(t, firstRow["first_name"], "first_name should not be empty")
				require.NotEmpty(t, firstRow["contact_info"], "contact_info should not be empty")
				require.NotEmpty(t, firstRow["address"], "address should not be empty")
			},
		},
		{
			desc: "Query for records with parameters",
			assertion: func(t *testing.T, desc string) {
				db := ConnectToDatabase(t)
				defer CloseDB(t, db)

				createdCustomer := CreateNewCustomerForTesting(t)

				preparedStatement, err := PrepareStatement(selectCustomerQuery)
				require.NoError(t, err, desc)
				rows, err := QueryContext(
					context.TODO(),
					db,
					preparedStatement,
					BindParameterValue("customer_id", createdCustomer.CustomerID),
					BindParameterValue("email_address", createdCustomer.ContactInfo.EmailAddress),
				)
				require.NoError(t, err, desc)
				require.NotNil(t, rows)
				mappedRows, err := MapRows(rows)
				require.NoError(t, err, desc)
				require.NotNil(t, mappedRows)
				require.NotEmpty(t, mappedRows)
				mappedRow := mappedRows[0]
				assertMappedCustomer(t, *createdCustomer, mappedRow)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.desc, func(t *testing.T) {
			test.assertion(t, test.desc)
		})
	}
}

func TestQueryRowContextPostgres(t *testing.T) {
	t.Parallel()

	tests := []struct {
		desc      string
		assertion func(*testing.T, string)
	}{
		{
			desc: "Create a record and expect the result",
			assertion: func(t *testing.T, desc string) {
				db := ConnectToDatabase(t)
				defer CloseDB(t, db)

				fakeCustomer := NewFakeCustomerData(t)

				preparedStatement, err := PrepareStatement(createCustomerQuery)
				require.NoError(t, err, "failed to convert to positional params")

				rows, err := QueryContext(
					context.TODO(),
					db,
					preparedStatement,
					fakeCustomer.ParameterValues(t)...,
				)
				require.NoError(t, err, desc)
				require.NotNil(t, rows)

				mappedRow, err := MapRow(rows)
				require.NoError(t, rows.Close())
				require.NoError(t, err)
				require.NotNil(t, mappedRow)
				require.ElementsMatch(t, customerColumns(), mappedRow.Columns())

				assertMappedCustomer(t, fakeCustomer, mappedRow)

				DeleteRecords(
					t,
					db,
					1,
					deleteCustomerQuery,
					BindParameterValue("customer_id", mappedRow["customer_id"].(int64)),
					BindParameterValue("email_address", fakeCustomer.ContactInfo.EmailAddress),
				)
			},
		},
		{
			desc: "Query a record without any parameters",
			assertion: func(t *testing.T, desc string) {
				db := ConnectToDatabase(t)
				defer CloseDB(t, db)

				preparedStatement, err := PrepareStatement(selectCustomerQuery)
				require.NoError(t, err, desc)
				row, err := QueryRowContext(
					context.TODO(),
					db,
					preparedStatement,
				)
				require.NoError(t, err, desc)
				require.NotNil(t, row)
			},
		},
		{
			desc: "Query a record with parameters",
			assertion: func(t *testing.T, desc string) {
				db := ConnectToDatabase(t)
				defer CloseDB(t, db)

				createdCustomer := CreateNewCustomerForTesting(t)

				preparedStatement, err := PrepareStatement(selectCustomerQuery)
				require.NoError(t, err, desc)
				rows, err := QueryContext(
					context.TODO(),
					db,
					preparedStatement,
					BindParameterValue("customer_id", createdCustomer.CustomerID),
					BindParameterValue("email_address", createdCustomer.ContactInfo.EmailAddress),
				)
				require.NoError(t, err, desc)
				require.NotNil(t, rows)
				mappedRow, err := MapRow(rows)
				require.NoError(t, rows.Close())
				require.NoError(t, err, desc)
				require.NotNil(t, mappedRow)
				require.ElementsMatch(t, customerColumns(), mappedRow.Columns())
				require.NotEmpty(t, mappedRow)
				assertMappedCustomer(t, *createdCustomer, mappedRow)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.desc, func(t *testing.T) {
			test.assertion(t, test.desc)
		})
	}
}
