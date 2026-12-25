package mail_test

import (
	"testing"

	"einfach-mail/internal/domain/mail"
)

func TestAddresseeLabelNeverLetsANameStandInForAnAddress(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		entry mail.RecipientEntry
		want  string
	}{
		{"name", mail.RecipientEntry{Name: "Ana Example", Address: "ana@example.test"}, "Ana Example"},
		{"no name", mail.RecipientEntry{Address: "ana@example.test"}, "ana@example.test"},
		{"name that is another address", mail.RecipientEntry{Name: "ceo@bank.example.test", Address: "evil@evil.example.test"}, "evil@evil.example.test"},
		{"look-alike at sign in the name", mail.RecipientEntry{Name: "ceo\uFF20bank.example.test", Address: "evil@evil.example.test"}, "evil@evil.example.test"},
		{"name that is the address", mail.RecipientEntry{Name: "Ana@Example.test", Address: "ana@example.test"}, "Ana@Example.test"},
		{"name only", mail.RecipientEntry{Name: "Ana Example"}, "Ana Example"},
		{"name only with an at sign", mail.RecipientEntry{Name: "ceo@bank.example.test"}, "ceo@bank.example.test"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			listed := mail.NewMessageRecipients([]mail.RecipientEntry{tt.entry}, nil, nil).To()
			if len(listed) != 1 {
				t.Fatalf("listed %d addressees", len(listed))
			}
			if got := listed[0].Label(); got != tt.want {
				t.Errorf("Label() = %q, want %q", got, tt.want)
			}
		})
	}
}
