package wire

import (
	"encoding/xml"
	"errors"
	"strings"
)

// ContactFields are ContactItemType properties.
type ContactFields struct {
	DisplayName       string            `xml:"DisplayName"`
	GivenName         string            `xml:"GivenName"`
	Surname           string            `xml:"Surname"`
	CompanyName       string            `xml:"CompanyName"`
	JobTitle          string            `xml:"JobTitle"`
	Department        string            `xml:"Department"`
	EmailAddresses    []DictionaryEntry `xml:"EmailAddresses>Entry"`
	PhoneNumbers      []DictionaryEntry `xml:"PhoneNumbers>Entry"`
	PhysicalAddresses []PhysicalAddress `xml:"PhysicalAddresses>Entry"`
	HasPicture        bool              `xml:"HasPicture"`
}

// DictionaryEntry is an indexed contact value, e.g. Key "EmailAddress1".
type DictionaryEntry struct {
	Key   string `xml:"Key,attr"`
	Value string `xml:",chardata"`
}

// PhysicalAddress is a contacts:PhysicalAddress entry.
type PhysicalAddress struct {
	Key             string `xml:"Key,attr"`
	Street          string `xml:"Street"`
	City            string `xml:"City"`
	State           string `xml:"State"`
	CountryOrRegion string `xml:"CountryOrRegion"`
	PostalCode      string `xml:"PostalCode"`
}

// ResolveNames resolves an ambiguous name, alias, SMTP address, or
// legacyExchangeDN ("EX" address) against Active Directory.
type ResolveNames struct {
	Entry string
}

type resolveNamesBody struct {
	XMLName          xml.Name `xml:"http://schemas.microsoft.com/exchange/services/2006/messages ResolveNames"`
	ReturnFullData   bool     `xml:"ReturnFullContactData,attr"`
	SearchScope      string   `xml:"SearchScope,attr"`
	ContactDataShape string   `xml:"ContactDataShape,attr,omitempty"`
	Entry            string   `xml:"UnresolvedEntry"`
}

func (ResolveNames) Action() string      { return "ResolveNames" }
func (ResolveNames) MinVersion() Version { return Exchange2007SP1 }
func (ResolveNames) ReadOnly() bool      { return true }

// Body implements [Operation]. ContactDataShape is a 2010 SP2+ attribute.
func (op ResolveNames) Body(v Version) (any, error) {
	if strings.TrimSpace(op.Entry) == "" {
		return nil, errors.New("ResolveNames: empty entry")
	}
	body := resolveNamesBody{ReturnFullData: true, SearchScope: "ActiveDirectory", Entry: op.Entry}
	if v >= Exchange2010SP2 {
		body.ContactDataShape = "AllProperties"
	}
	return body, nil
}

// ResolveNamesResponse decodes ResolveNames.
type ResolveNamesResponse struct {
	Messages List[ResolveNamesMessage] `xml:"ResponseMessages"`
}

// ResolveNamesMessage carries the resolution set.
type ResolveNamesMessage struct {
	ResponseMessage
	Resolutions []Resolution `xml:"ResolutionSet>Resolution"`
}

// Resolution is one resolved mailbox with optional directory contact data.
type Resolution struct {
	Mailbox Mailbox `xml:"Mailbox"`
	Contact *Item   `xml:"Contact"`
}

// Results returns the resolutions. Multiple matches arrive as a Warning and
// are results; no match is an empty result, not an error.
func (m ResolveNamesMessage) Results() ([]Resolution, error) {
	if m.Class == ClassError && m.Code == CodeNameResolutionNoResults {
		return []Resolution{}, nil
	}
	if err := m.Err(); err != nil {
		return nil, err
	}
	return m.Resolutions, nil
}

// SMTPAddress returns the resolved SMTP address, using the directory
// contact's "SMTP:" proxy entries when the mailbox has EX routing.
func (r Resolution) SMTPAddress() (string, bool) {
	if address, ok := r.Mailbox.SMTPAddress(); ok {
		return address, true
	}
	if r.Contact == nil {
		return "", false
	}
	for _, entry := range r.Contact.EmailAddresses {
		if address := StripSMTPPrefix(entry.Value); address != entry.Value && strings.Contains(address, "@") {
			return address, true
		}
	}
	return "", false
}

// ExpandDL lists the members of a distribution list.
type ExpandDL struct {
	EmailAddress string
}

type expandDLBody struct {
	XMLName xml.Name `xml:"http://schemas.microsoft.com/exchange/services/2006/messages ExpandDL"`
	Mailbox struct {
		EmailAddress string `xml:"http://schemas.microsoft.com/exchange/services/2006/types EmailAddress"`
	} `xml:"Mailbox"`
}

func (ExpandDL) Action() string      { return "ExpandDL" }
func (ExpandDL) MinVersion() Version { return Exchange2007SP1 }
func (ExpandDL) ReadOnly() bool      { return true }

// Body implements [Operation].
func (op ExpandDL) Body(Version) (any, error) {
	if strings.TrimSpace(op.EmailAddress) == "" {
		return nil, errors.New("ExpandDL: empty address")
	}
	var body expandDLBody
	body.Mailbox.EmailAddress = op.EmailAddress
	return body, nil
}

// ExpandDLResponse decodes ExpandDL.
type ExpandDLResponse struct {
	Messages List[ExpandDLMessage] `xml:"ResponseMessages"`
}

// ExpandDLMessage lists DLExpansion/Mailbox members.
type ExpandDLMessage struct {
	ResponseMessage
	Members []Mailbox `xml:"DLExpansion>Mailbox"`
}

// GetUserPhoto fetches a user's directory photo (Exchange 2013+).
type GetUserPhoto struct {
	Email string
	// Size is a UserPhotoSize such as "HR96x96" (the default).
	Size string
}

type getUserPhotoBody struct {
	XMLName xml.Name `xml:"http://schemas.microsoft.com/exchange/services/2006/messages GetUserPhoto"`
	Email   string   `xml:"Email"`
	Size    string   `xml:"SizeRequested"`
}

func (GetUserPhoto) Action() string      { return "GetUserPhoto" }
func (GetUserPhoto) MinVersion() Version { return Exchange2013 }
func (GetUserPhoto) ReadOnly() bool      { return true }

// Body implements [Operation].
func (op GetUserPhoto) Body(Version) (any, error) {
	if strings.TrimSpace(op.Email) == "" {
		return nil, errors.New("GetUserPhoto: empty email")
	}
	size := op.Size
	if size == "" {
		size = "HR96x96"
	}
	return getUserPhotoBody{Email: op.Email, Size: size}, nil
}

// GetUserPhotoResponse is a single-message response.
type GetUserPhotoResponse struct {
	ResponseMessage
	HasChanged  bool   `xml:"HasChanged"`
	PictureData string `xml:"PictureData"`
}

// Picture returns the decoded photo bytes.
func (r GetUserPhotoResponse) Picture() ([]byte, error) {
	if err := r.Err(); err != nil {
		return nil, err
	}
	return decodeBase64("user photo", r.PictureData)
}
