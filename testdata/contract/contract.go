package contract

import (
	"github.com/google/uuid"
	"github.com/neumachen/sqlext"
)

type CustomID int64

type Port uint16

type Score float32

type OrderID uuid.UUID

type Amount sqlext.Numeric

var _ = sqlext.BindColumn("id", func(int) error { return nil })
var _ = sqlext.BindColumn("id", func(uint) error { return nil })
var _ = sqlext.BindColumn("id", func(uintptr) error { return nil })
var _ = sqlext.BindColumn("pair", func(complex64) error { return nil })
var _ = sqlext.BindColumn("pair", func(complex128) error { return nil })
var _ sqlext.ColumnValue[*int64]
var _ = sqlext.BindColumn("data", func(map[string]string) error { return nil })
var _ = sqlext.BindColumn("object", func(struct{}) error { return nil })
var _ = sqlext.BindColumn("id", func(CustomID) error { return nil })
var _ = sqlext.BindColumn("port", func(Port) error { return nil })
var _ = sqlext.BindColumn("score", func(Score) error { return nil })
var _ = sqlext.BindColumn("order", func(OrderID) error { return nil })
var _ = sqlext.BindColumn("order", func([16]byte) error { return nil })
var _ = sqlext.BindColumn("amount", func(Amount) error { return nil })
var _ = sqlext.BindColumn("amount", func(*sqlext.Numeric) error { return nil })
var _ = sqlext.BindNullableColumn[any]("data", nil)

// Document decodes JSON itself but is not a ColumnType member.
type Document struct{}

func (*Document) UnmarshalJSON([]byte) error { return nil }

var _ = sqlext.BindJSONColumn("data", new(int64))
var _ = sqlext.BindJSONColumn("data", new(Document))
var _ = sqlext.BindJSONColumn("data", new(sqlext.Numeric))
