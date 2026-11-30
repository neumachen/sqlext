package sqlext_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
)

type exampleContact struct {
	Email string `json:"email"`
}

type exampleCustomer struct {
	ID      int64
	Name    sqlext.ColumnValue[string]
	Contact exampleContact
}

// exampleCustomerFields is defined once and shared by every query that reads
// customers; it holds no record and no row state.
var exampleCustomerFields = []sqlext.FieldBinding[exampleCustomer]{
	sqlext.BindField("id", func(c *exampleCustomer, v int64) error { c.ID = v; return nil }),
	sqlext.BindNullableField("name", func(c *exampleCustomer, v sqlext.ColumnValue[string]) error { c.Name = v; return nil }),
	sqlext.BindField("contact", func(c *exampleCustomer, v []byte) error { return json.Unmarshal(v, &c.Contact) }),
}

func readExampleCustomers(db *sql.DB) (result []exampleCustomer, err error) {
	rows, err := db.QueryContext(context.Background(), "fixture")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	scanner, err := sqlext.NewRowScanner(rows, exampleCustomerFields...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var customer exampleCustomer
		if err := scanner.Scan(&customer); err != nil {
			return nil, err
		}
		result = append(result, customer)
	}
	return result, rows.Err()
}

func ExampleNewRowScanner() {
	db := sql.OpenDB(scantest.Connector(&scantest.Fixture{
		Columns: []string{"contact", "id", "name"},
		Values: [][]driver.Value{
			{[]byte(`{"email":"ada@example.test"}`), int64(7), "Ada"},
			{nil, int64(8), nil},
		},
	}))
	customers, err := readExampleCustomers(db)
	if err = errors.Join(err, db.Close()); err != nil {
		fmt.Println(err)
		return
	}
	for _, customer := range customers {
		fmt.Printf("id=%d name=%q null=%t email=%q\n", customer.ID, customer.Name.Value(), customer.Name.IsNull(), customer.Contact.Email)
	}
	// Output:
	// id=7 name="Ada" null=false email="ada@example.test"
	// id=8 name="" null=true email=""
}
