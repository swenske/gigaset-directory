package directory

import (
	"encoding/xml"
	"strconv"

	"github.com/swenske/gigaset-directory/internal/store"
)

// listResponse and entry mirror the schema confirmed against real
// hardware in docs/protocol-notes.md: fn=first name, ln=last name,
// number type tags hm/mb/bp/fx for home/mobile/work/fax. If a contact
// has more than one number of the same type, only the first is encoded
// (see store.Number and docs/protocol-notes.md's "still unconfirmed"
// section - no prior art or captured traffic settles how a base station
// expects a second same-type number to be represented).
type listResponse struct {
	XMLName xml.Name `xml:"list"`
	Resp    string   `xml:"response,attr"`
	Type    string   `xml:"type,attr"`
	Total   int      `xml:"total,attr"`
	First   int      `xml:"first,attr"`
	Last    int      `xml:"last,attr"`
	Entries []entry  `xml:"entry"`
}

type entry struct {
	ID        string `xml:"id,attr"`
	FirstName string `xml:"fn,omitempty"`
	LastName  string `xml:"ln,omitempty"`
	Home      string `xml:"hm,omitempty"`
	Mobile    string `xml:"mb,omitempty"`
	Work      string `xml:"bp,omitempty"`
	Fax       string `xml:"fx,omitempty"`
}

// errorResponse is the (unconfirmed - see docs/protocol-notes.md) error
// shape from the PHP prior art, used as a best-effort structured
// response for a request this server can't fulfil, rather than a bare
// HTTP error a base station may not expect.
type errorResponse struct {
	XMLName xml.Name `xml:"error"`
	Resp    string   `xml:"response,attr"`
	Type    string   `xml:"type,attr"`
	ErrorID int      `xml:"errorid"`
	Message string   `xml:"message"`
}

func contactToEntry(c store.Contact) entry {
	e := entry{
		ID:        strconv.FormatInt(c.ID, 10),
		FirstName: c.FirstName,
		LastName:  c.LastName,
	}
	for _, n := range c.Numbers {
		switch n.Type {
		case "home":
			if e.Home == "" {
				e.Home = n.Value
			}
		case "mobile":
			if e.Mobile == "" {
				e.Mobile = n.Value
			}
		case "work":
			if e.Work == "" {
				e.Work = n.Value
			}
		case "fax":
			if e.Fax == "" {
				e.Fax = n.Value
			}
		}
	}
	return e
}

func marshalList(contacts []store.Contact, respCommand string, total, first, last int) []byte {
	entries := make([]entry, len(contacts))
	for i, c := range contacts {
		entries[i] = contactToEntry(c)
	}
	body := listResponse{
		Resp:    respCommand,
		Type:    "pb",
		Total:   total,
		First:   first,
		Last:    last,
		Entries: entries,
	}
	out, err := xml.Marshal(body)
	if err != nil {
		// entry/listResponse have no field type xml.Marshal can fail on
		// (plain strings/ints only) - this is unreachable in practice,
		// but fall back to an empty, well-formed list rather than panic
		// or return truncated bytes.
		return []byte(xml.Header)
	}
	return append([]byte(xml.Header), out...)
}

func marshalError(respCommand string, errorID int, message string) []byte {
	body := errorResponse{
		Resp:    respCommand,
		Type:    "pb",
		ErrorID: errorID,
		Message: message,
	}
	out, err := xml.Marshal(body)
	if err != nil {
		return []byte(xml.Header)
	}
	return append([]byte(xml.Header), out...)
}
