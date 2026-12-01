package sqlext

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jaswdr/faker"
	"github.com/neumachen/randata"
	"github.com/rs/xid"
	"github.com/stretchr/testify/require"
)

type TestingDataType struct {
	ID        int64
	UUID      string
	Word      string
	Paragraph string
	Metadata  json.RawMessage
	CreatedAt time.Time
}

func (t *TestingDataType) ParameterValues() []BindParameterValueFunc {
	return []BindParameterValueFunc{
		BindParameterValue("uuid", t.UUID),
		BindParameterValue("word", t.Word),
		BindParameterValue("paragraph", t.Paragraph),
		BindParameterValue("metadata", t.Metadata),
		BindParameterValue("created_at", t.CreatedAt),
	}
}

func NewFakeTestingDataType(t *testing.T) *TestingDataType {
	genUUID := uuid.New()
	fake := faker.New()

	mapData := map[string]any{
		fake.Lorem().Text(1): fake.Lorem().Text(1),
	}

	b, err := json.Marshal(mapData)
	require.NoError(t, err)
	metadata := json.RawMessage(b)

	return &TestingDataType{
		UUID:      genUUID.String(),
		Word:      fake.Lorem().Text(10),
		Paragraph: fake.Lorem().Text(100),
		Metadata:  metadata,
		// TIMESTAMPTZ stores microseconds; truncate so the value read back
		// equals the value inserted.
		CreatedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
}

type Address struct {
	randata.Address
	AddressID int `json:"address_id,omitempty"`
}

type ContactInfo struct {
	EmailAddressID int    `json:"email_address_id,omitempty"`
	EmailAddress   string `json:"email_address"`
}

type Customer struct {
	CustomerID  int64        `json:"customer_id,omitempty"`
	LastName    string       `json:"last_name,omitempty"`
	FirstName   string       `json:"first_name,omitempty"`
	ContactInfo *ContactInfo `json:"contact_info,omitempty"`
	Address     *Address     `json:"address,omitempty"`
}

func (c Customer) ParameterValues(t *testing.T) []BindParameterValueFunc {
	contactInfo, err := json.Marshal(c.ContactInfo)
	require.NoError(t, err)
	address, err := json.Marshal(c.Address)
	require.NoError(t, err)
	return []BindParameterValueFunc{
		BindParameterValue("last_name", c.LastName),
		BindParameterValue("first_name", c.FirstName),
		BindParameterValue("contact_info", contactInfo),
		BindParameterValue("address", address),
	}
}

func NewFakeCustomerData(t *testing.T) Customer {
	t.Helper()

	// Parallel tests need unique email addresses, which the xid-based local
	// part below provides. r is local to each call and serializes nothing.
	var r sync.Mutex
	r.Lock()
	defer r.Unlock()

	randomAddress, err := randata.USAddress()
	require.NoError(t, err)

	fake := faker.NewWithSeed(rand.NewSource(time.Now().UTC().UnixNano()))

	guid := xid.New()
	emailAddress := fmt.Sprintf("%s@%s", guid.String(), fake.Internet().Domain())

	c := Customer{}
	c.LastName = fake.Person().LastName()
	c.FirstName = fake.Person().FirstName()
	c.ContactInfo = &ContactInfo{
		EmailAddress: emailAddress,
	}
	c.Address = &Address{
		Address: *randomAddress,
	}

	return c
}
