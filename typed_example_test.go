package sqlext_test

import (
	"encoding/json"

	"github.com/neumachen/sqlext"
)

type exampleContact struct {
	Email string `json:"email"`
}

type exampleCustomer struct {
	ID      int64
	Name    sqlext.ColumnValue[string]
	Contact exampleContact
}

func (c *exampleCustomer) ColumnBinders() sqlext.ColumnBinders {
	return sqlext.DefineColumnBinders(
		sqlext.BindColumn("id", func(v int64) error { c.ID = v; return nil }),
		sqlext.BindNullableColumn("name", func(v sqlext.ColumnValue[string]) error { c.Name = v; return nil }),
		sqlext.BindColumn("contact", func(v []byte) error { return json.Unmarshal(v, &c.Contact) }),
	)
}
