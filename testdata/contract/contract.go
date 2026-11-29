package contract

import (
	"net/netip"

	"github.com/google/uuid"
	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
)

type CustomID int64

type Port uint16

type Score float32

type OrderID uuid.UUID

type Amount sqlext.Numeric

type Network netip.Prefix

type Block postgres.CIDR

type Delay postgres.Interval

type Day postgres.Date

type TimeOfDay postgres.Time

type ScheduledAt postgres.Timestamp

type ReceivedAt postgres.TimestampTZ

type Period postgres.DateRange

type Span postgres.TimestampRange

type During postgres.TimestampTZRange

type Seats postgres.Int4Range

type Serials postgres.Int8Range

type Amounts postgres.NumericRange

type Tags postgres.TextArray

type IDs postgres.BigIntArray

type Refs postgres.UUIDArray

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
var _ = sqlext.BindColumn("addr", func(Network) error { return nil })
var _ = sqlext.BindColumn("addr", func(*netip.Prefix) error { return nil })
var _ = sqlext.BindColumn("addr", func(netip.Addr) error { return nil })
var _ = sqlext.BindColumn("net", func(Block) error { return nil })
var _ = sqlext.BindColumn("net", func(*postgres.CIDR) error { return nil })
var _ = sqlext.BindColumn("delay", func(Delay) error { return nil })
var _ = sqlext.BindColumn("delay", func(*postgres.Interval) error { return nil })
var _ = sqlext.BindColumn("day", func(Day) error { return nil })
var _ = sqlext.BindColumn("day", func(*postgres.Date) error { return nil })
var _ = sqlext.BindColumn("clock", func(TimeOfDay) error { return nil })
var _ = sqlext.BindColumn("clock", func(*postgres.Time) error { return nil })
var _ = sqlext.BindColumn("scheduled_at", func(ScheduledAt) error { return nil })
var _ = sqlext.BindColumn("scheduled_at", func(*postgres.Timestamp) error { return nil })
var _ = sqlext.BindColumn("received_at", func(ReceivedAt) error { return nil })
var _ = sqlext.BindColumn("received_at", func(*postgres.TimestampTZ) error { return nil })
var _ = sqlext.BindColumn("period", func(Period) error { return nil })
var _ = sqlext.BindColumn("period", func(*postgres.DateRange) error { return nil })
var _ = sqlext.BindColumn("span", func(Span) error { return nil })
var _ = sqlext.BindColumn("span", func(*postgres.TimestampRange) error { return nil })
var _ = sqlext.BindColumn("span", func(postgres.RangeBound[postgres.Timestamp]) error { return nil })
var _ = sqlext.BindColumn("during", func(During) error { return nil })
var _ = sqlext.BindColumn("during", func(*postgres.TimestampTZRange) error { return nil })
var _ = sqlext.BindColumn("during", func(postgres.RangeBound[postgres.TimestampTZ]) error { return nil })
var _ = sqlext.BindColumn("seats", func(Seats) error { return nil })
var _ = sqlext.BindColumn("seats", func(*postgres.Int4Range) error { return nil })
var _ = sqlext.BindColumn("serials", func(Serials) error { return nil })
var _ = sqlext.BindColumn("serials", func(*postgres.Int8Range) error { return nil })
var _ = sqlext.BindColumn("amounts", func(Amounts) error { return nil })
var _ = sqlext.BindColumn("amounts", func(*postgres.NumericRange) error { return nil })
var _ = sqlext.BindColumn("amounts", func(postgres.RangeBound[sqlext.Numeric]) error { return nil })
var _ = sqlext.BindColumn("tags", func(Tags) error { return nil })
var _ = sqlext.BindColumn("tags", func(*postgres.TextArray) error { return nil })
var _ = sqlext.BindColumn("tags", func([]string) error { return nil })
var _ = sqlext.BindColumn("ids", func(IDs) error { return nil })
var _ = sqlext.BindColumn("ids", func(*postgres.BigIntArray) error { return nil })
var _ = sqlext.BindColumn("ids", func([]int64) error { return nil })
var _ = sqlext.BindColumn("refs", func(Refs) error { return nil })
var _ = sqlext.BindColumn("refs", func(*postgres.UUIDArray) error { return nil })
var _ = sqlext.BindColumn("refs", func([]uuid.UUID) error { return nil })
var _ = sqlext.BindNullableColumn[any]("data", nil)

// Document decodes JSON itself but is not a ColumnType member.
type Document struct{}

func (*Document) UnmarshalJSON([]byte) error { return nil }

var _ = sqlext.BindJSONColumn("data", new(int64))
var _ = sqlext.BindJSONColumn("data", new(Document))
var _ = sqlext.BindJSONColumn("data", new(sqlext.Numeric))

type FieldID int64

type FieldFlag bool

// BindField and BindNullableField constrain the value type like BindColumn.
var _ = sqlext.BindField("id", func(*Document, FieldID) error { return nil })
var _ = sqlext.BindNullableField("flag", func(*Document, sqlext.ColumnValue[FieldFlag]) error { return nil })
