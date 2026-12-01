package sqlext_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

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

// The customer bindings are defined once and shared by every query that reads
// customers; they hold no record and no row state. Each one is named so that a
// query reading only some columns can pick the bindings it needs, or replace
// one, without repeating the others.
var (
	exampleIDField      = sqlext.BindField("id", func(c *exampleCustomer, v int64) error { c.ID = v; return nil })
	exampleNameField    = sqlext.BindNullableField("name", func(c *exampleCustomer, v sqlext.ColumnValue[string]) error { c.Name = v; return nil })
	exampleContactField = sqlext.BindField("contact", func(c *exampleCustomer, v []byte) error { return json.Unmarshal(v, &c.Contact) })

	exampleCustomerFields = []sqlext.FieldBinding[exampleCustomer]{exampleIDField, exampleNameField, exampleContactField}
)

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

// scanOneCustomer reads the single row that db returns into dst.
func scanOneCustomer(db *sql.DB, dst *exampleCustomer, fields []sqlext.FieldBinding[exampleCustomer]) (err error) {
	rows, err := db.QueryContext(context.Background(), "fixture")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	scanner, err := sqlext.NewRowScanner(rows, fields...)
	if err != nil {
		return err
	}
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return sql.ErrNoRows
	}
	if err := scanner.Scan(dst); err != nil {
		return err
	}
	return rows.Err()
}

func ExampleNewRowScanner_projection() {
	// A summary query reads only id and name. It reuses the shared id binding
	// and, for this query only, replaces the name binding with one that trims;
	// SQL NULL skips the setter and leaves Name NULL.
	summaryFields := []sqlext.FieldBinding[exampleCustomer]{
		exampleIDField,
		sqlext.BindField("name", func(c *exampleCustomer, v string) error {
			c.Name = sqlext.NewColumnValue(strings.TrimSpace(v))
			return nil
		}),
	}
	full := sql.OpenDB(scantest.Connector(&scantest.Fixture{
		Columns: []string{"contact", idColumn, nameColumn},
		Values:  [][]driver.Value{{[]byte(`{"email":"ada@example.test"}`), int64(7), "  Ada  "}},
	}))
	// Columns match bindings by name, not position: name comes first here.
	summary := sql.OpenDB(scantest.Connector(&scantest.Fixture{
		Columns: []string{nameColumn, idColumn},
		Values:  [][]driver.Value{{"  Ada  ", int64(7)}},
	}))

	// Scan replaces the whole destination, so the second scan resets the
	// contact that the first one stored to its zero value.
	var customer exampleCustomer
	err := scanOneCustomer(full, &customer, exampleCustomerFields)
	if err == nil {
		fmt.Printf("full:    id=%d name=%q email=%q\n", customer.ID, customer.Name.Value(), customer.Contact.Email)
		err = scanOneCustomer(summary, &customer, summaryFields)
	}
	if err = errors.Join(err, full.Close(), summary.Close()); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("summary: id=%d name=%q email=%q\n", customer.ID, customer.Name.Value(), customer.Contact.Email)
	// Output:
	// full:    id=7 name="  Ada  " email="ada@example.test"
	// summary: id=7 name="Ada" email=""
}
