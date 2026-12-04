package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"

	appshared "einfach-mail/internal/application/shared"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews"
	"einfach-mail/internal/providers/ews/wire"
)

// ErrUserPhotoNotFound reports that the directory has no photo for the user.
var ErrUserPhotoNotFound = errors.New("user photo not found")

// DirectoryContact carries optional Active Directory contact properties from
// ResolveNames. Format redacts all fields.
type DirectoryContact struct {
	DisplayName  string
	GivenName    string
	Surname      string
	CompanyName  string
	JobTitle     string
	Department   string
	PhoneNumbers []wire.DictionaryEntry
	HasPicture   bool
}

func (DirectoryContact) String() string {
	return "DirectoryContact(" + domainshared.Redacted + ")"
}

// Format prints the redacted form for every verb.
func (c DirectoryContact) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, c.String())
}

// ResolvedRecipient is one directory or mailbox match from ResolveNames.
// Format redacts all fields.
type ResolvedRecipient struct {
	DisplayName  string
	EmailAddress string
	RoutingType  string
	MailboxType  string
	Contact      *DirectoryContact
}

func (ResolvedRecipient) String() string {
	return "ResolvedRecipient(" + domainshared.Redacted + ")"
}

// Format prints the redacted form for every verb.
func (r ResolvedRecipient) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, r.String())
}

// DistributionListMember is one member returned by ExpandDL.
// Format redacts all fields.
type DistributionListMember struct {
	DisplayName  string
	EmailAddress string
	RoutingType  string
	MailboxType  string
}

func (DistributionListMember) String() string {
	return "DistributionListMember(" + domainshared.Redacted + ")"
}

// Format prints the redacted form for every verb.
func (m DistributionListMember) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, m.String())
}

// UserPhoto holds a user's directory photo bytes from GetUserPhoto.
type UserPhoto struct {
	Data       []byte
	HasChanged bool
}

// ResolveNames resolves an ambiguous name, alias, SMTP address, or EX address
// against Active Directory for autocomplete and EX->SMTP resolution.
func (p *Provider) ResolveNames(
	ctx context.Context,
	accountID domainshared.AccountID,
	entry string,
) ([]ResolvedRecipient, error) {
	session, err := p.requireSession(accountID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(entry) == "" {
		return []ResolvedRecipient{}, nil
	}

	resp, err := ews.Call[wire.ResolveNamesResponse](ctx, session.ews, wire.ResolveNames{Entry: entry})
	if err != nil {
		return nil, mapSessionReadError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return nil, appshared.ErrInvalidResponse
	}
	resolutions, err := msg.Results()
	if err != nil {
		return nil, mapSessionReadError(err)
	}

	out := make([]ResolvedRecipient, 0, len(resolutions))
	for _, res := range resolutions {
		email, ok := res.SMTPAddress()
		if !ok {
			email = wire.StripSMTPPrefix(res.Mailbox.EmailAddress)
		}
		displayName := strings.TrimSpace(res.Mailbox.Name)
		var contact *DirectoryContact
		if res.Contact != nil {
			if displayName == "" {
				displayName = strings.TrimSpace(res.Contact.DisplayName)
			}
			contact = &DirectoryContact{
				DisplayName:  strings.TrimSpace(res.Contact.DisplayName),
				GivenName:    strings.TrimSpace(res.Contact.GivenName),
				Surname:      strings.TrimSpace(res.Contact.Surname),
				CompanyName:  strings.TrimSpace(res.Contact.CompanyName),
				JobTitle:     strings.TrimSpace(res.Contact.JobTitle),
				Department:   strings.TrimSpace(res.Contact.Department),
				PhoneNumbers: append([]wire.DictionaryEntry(nil), res.Contact.PhoneNumbers...),
				HasPicture:   res.Contact.HasPicture,
			}
		}
		out = append(out, ResolvedRecipient{
			DisplayName:  displayName,
			EmailAddress: email,
			RoutingType:  res.Mailbox.RoutingType,
			MailboxType:  res.Mailbox.MailboxType,
			Contact:      contact,
		})
	}
	return out, nil
}

// ExpandDL expands a distribution list into its member mailboxes.
func (p *Provider) ExpandDL(
	ctx context.Context,
	accountID domainshared.AccountID,
	emailAddress string,
) ([]DistributionListMember, error) {
	session, err := p.requireSession(accountID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(emailAddress) == "" {
		return nil, appshared.ErrInvalidResponse
	}

	resp, err := ews.Call[wire.ExpandDLResponse](ctx, session.ews, wire.ExpandDL{EmailAddress: emailAddress})
	if err != nil {
		return nil, mapSessionReadError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return nil, appshared.ErrInvalidResponse
	}
	if msgErr := msg.Err(); msgErr != nil {
		if wire.HasCode(msgErr, wire.CodeNameResolutionNoResults, wire.CodeItemNotFound) {
			return []DistributionListMember{}, nil
		}
		return nil, mapSessionReadError(msgErr)
	}

	out := make([]DistributionListMember, 0, len(msg.Members))
	for _, member := range msg.Members {
		out = append(out, DistributionListMember{
			DisplayName:  strings.TrimSpace(member.Name),
			EmailAddress: wire.StripSMTPPrefix(member.EmailAddress),
			RoutingType:  member.RoutingType,
			MailboxType:  member.MailboxType,
		})
	}
	return out, nil
}

// GetUserPhoto fetches a directory user photo (Exchange 2013+).
func (p *Provider) GetUserPhoto(
	ctx context.Context,
	accountID domainshared.AccountID,
	emailAddress string,
	size string,
) (UserPhoto, error) {
	session, err := p.requireSession(accountID)
	if err != nil {
		return UserPhoto{}, err
	}
	if strings.TrimSpace(emailAddress) == "" {
		return UserPhoto{}, appshared.ErrInvalidResponse
	}

	resp, err := ews.Call[wire.GetUserPhotoResponse](ctx, session.ews, wire.GetUserPhoto{
		Email: emailAddress,
		Size:  size,
	})
	if err != nil {
		return UserPhoto{}, mapSessionReadError(err)
	}
	if msgErr := resp.Err(); msgErr != nil {
		if wire.HasCode(msgErr, "ErrorPhotoHasNotBeenSet", "ErrorNonExistentMailbox", wire.CodeItemNotFound) {
			return UserPhoto{}, ErrUserPhotoNotFound
		}
		return UserPhoto{}, mapSessionReadError(msgErr)
	}
	pic, err := resp.Picture()
	if err != nil {
		return UserPhoto{}, appshared.ErrInvalidResponse
	}
	return UserPhoto{Data: pic, HasChanged: resp.HasChanged}, nil
}
