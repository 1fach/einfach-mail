package mail_test

import (
	"fmt"
	"strings"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared/redacttest"
)

func entries(prefix string, count int) []mail.RecipientEntry {
	list := make([]mail.RecipientEntry, count)
	for i := range list {
		list[i] = mail.RecipientEntry{
			Name:    fmt.Sprintf("%s name %d", prefix, i),
			Address: fmt.Sprintf("%s%d@example.test", prefix, i),
		}
	}
	return list
}

func TestSanitizeDisplayName(t *testing.T) {
	t.Parallel()
	cases := map[string]struct{ raw, want string }{
		"plain":              {"Ada Lin", "Ada Lin"},
		"right-to-left":      {"Ada\u202eLin", "Ada Lin"},
		"isolates":           {"Ada\u2066\u2067\u2068\u2069Lin", "Ada Lin"},
		"direction marks":    {"Ada\u200e\u200fLin", "Ada Lin"},
		"line breaks":        {"Ada\r\nLin", "Ada Lin"},
		"separators":         {"Ada\u2028Lin\u2029Moss", "Ada Lin Moss"},
		"control":            {"Ada\x00\x07\x7fLin", "Ada Lin"},
		"invalid utf-8":      {"Ada\xffLin", "Ada Lin"},
		"surrounding spaces": {"  Ada   Lin  ", "Ada Lin"},
		"only separators":    {"\x00\n\t\u202e", ""},
		"empty":              {"", ""},
		"long":               {strings.Repeat("é", 10000), strings.Repeat("é", mail.MaxDisplayNameRunes)},
		"cut inside a space": {strings.Repeat("a", 255) + " bcde", strings.Repeat("a", 255)},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := mail.SanitizeDisplayName(tc.raw)
			if got != tc.want {
				t.Errorf("SanitizeDisplayName(%q) = %q, want %q", tc.raw, got, tc.want)
			}
			if again := mail.SanitizeDisplayName(got); again != got {
				t.Errorf("sanitizing twice changed %q to %q", got, again)
			}
		})
	}
}

func TestNewMessageRecipientsKeepsEachListInOrder(t *testing.T) {
	t.Parallel()
	got := mail.NewMessageRecipients(
		[]mail.RecipientEntry{{Name: "Ada Lin", Address: "ada@example.test"}, {Name: "Elena Rostova", Address: "elena@example.test"}},
		[]mail.RecipientEntry{{Name: "Samira Khan", Address: "samira@example.test"}},
		[]mail.RecipientEntry{{Address: "quiet@example.test"}},
	)
	if len(got.To()) != 2 || len(got.Cc()) != 1 || len(got.Bcc()) != 1 || got.Unlisted() != 0 {
		t.Fatalf("lists = %d, %d, %d, unlisted %d, want 2, 1, 1, 0", len(got.To()), len(got.Cc()), len(got.Bcc()), got.Unlisted())
	}
	if got.To()[0].Name() != "Ada Lin" || got.To()[1].Name() != "Elena Rostova" || got.Cc()[0].Name() != "Samira Khan" {
		t.Errorf("order or names changed")
	}
	address, ok := got.To()[1].Address().Get()
	if !ok || address.Value() != "elena@example.test" {
		t.Errorf("To[1] address = %v, %v", address, ok)
	}
	if bcc := got.Bcc()[0]; bcc.Name() != "" || !bcc.Address().IsSome() {
		t.Errorf("an address-only entry must keep an empty name and its address")
	}
}

func TestNewMessageRecipientsClassifiesEntries(t *testing.T) {
	t.Parallel()
	got := mail.NewMessageRecipients([]mail.RecipientEntry{
		{Name: "Name Only"},
		{Name: "Legacy", Address: "/O=EXAMPLE/OU=EXCHANGE/CN=RECIPIENTS/CN=LEGACY"},
		{Name: "Display <inside@example.test>", Address: "not an address"},
		{Name: "  Spaced  ", Address: "  spaced@example.test  "},
		{},
		{Name: "\u202e\x00", Address: ""},
		{Address: "bad@@example.test"},
	}, nil, nil)
	to := got.To()
	if len(to) != 4 || got.Unlisted() != 3 {
		t.Fatalf("kept %d, unlisted %d, want 4 and 3", len(to), got.Unlisted())
	}
	for i, wantName := range []string{"Name Only", "Legacy", "Display <inside@example.test>", "Spaced"} {
		if to[i].Name() != wantName {
			t.Errorf("To[%d] name = %q, want %q", i, to[i].Name(), wantName)
		}
	}
	for _, i := range []int{0, 1, 2} {
		if to[i].Address().IsSome() {
			t.Errorf("To[%d] must have no address", i)
		}
	}
	if address, _ := to[3].Address().Get(); address.Value() != "spaced@example.test" {
		t.Errorf("To[3] address = %q, want it trimmed", address.Value())
	}
}

func TestNewMessageRecipientsCapsAllThreeListsAndCountsTheRest(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		to, cc, bcc             int
		wantTo, wantCc, wantBcc int
		wantUnlisted            int
	}{
		"exactly the cap":     {to: 600, cc: 300, bcc: 100, wantTo: 600, wantCc: 300, wantBcc: 100},
		"bcc crosses the cap": {to: 600, cc: 300, bcc: 150, wantTo: 600, wantCc: 300, wantBcc: 100, wantUnlisted: 50},
		"cc crosses the cap":  {to: 900, cc: 300, bcc: 5, wantTo: 900, wantCc: 100, wantBcc: 0, wantUnlisted: 205},
		"to alone is over":    {to: 1500, cc: 2, bcc: 3, wantTo: 1000, wantUnlisted: 505},
		"one over":            {to: 1001, wantTo: 1000, wantUnlisted: 1},
		"nothing at all":      {},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := mail.NewMessageRecipients(entries("to", tc.to), entries("cc", tc.cc), entries("bcc", tc.bcc))
			if len(got.To()) != tc.wantTo || len(got.Cc()) != tc.wantCc || len(got.Bcc()) != tc.wantBcc || got.Unlisted() != tc.wantUnlisted {
				t.Errorf("lists = %d, %d, %d, unlisted %d, want %d, %d, %d, %d",
					len(got.To()), len(got.Cc()), len(got.Bcc()), got.Unlisted(),
					tc.wantTo, tc.wantCc, tc.wantBcc, tc.wantUnlisted)
			}
		})
	}
}

func TestNewMessageRecipientsCountsUnusableEntriesBeforeTheCapToo(t *testing.T) {
	t.Parallel()
	to := append(make([]mail.RecipientEntry, 10), entries("to", 1005)...)
	got := mail.NewMessageRecipients(to, nil, nil)
	if len(got.To()) != 1000 || got.Unlisted() != 15 {
		t.Fatalf("kept %d, unlisted %d, want 1000 and 15 (10 unusable, 5 over the cap)", len(got.To()), got.Unlisted())
	}
}

func TestMessageRecipientsAccessorsReturnCopies(t *testing.T) {
	t.Parallel()
	got := mail.NewMessageRecipients(entries("to", 2), entries("cc", 1), entries("bcc", 1))
	got.To()[0] = mail.Addressee{}
	got.Cc()[0] = mail.Addressee{}
	got.Bcc()[0] = mail.Addressee{}
	if got.To()[0].Name() != "to name 0" || got.Cc()[0].Name() != "cc name 0" || got.Bcc()[0].Name() != "bcc name 0" {
		t.Fatal("changing a returned slice changed the recipients")
	}
}

func TestMessageContentKeepsBodyAndRecipients(t *testing.T) {
	t.Parallel()
	body := mail.NewMessageBody(mail.BodyTypeText, "synthetic body")
	recipients := mail.NewMessageRecipients(entries("to", 1), nil, nil)
	content := mail.NewMessageContent(body, recipients)
	if content.Body().Content() != "synthetic body" || content.Body().ContentType() != mail.BodyTypeText {
		t.Errorf("body = %v", content.Body())
	}
	if len(content.Recipients().To()) != 1 {
		t.Errorf("recipients were lost")
	}
}

func TestRecipientTypesPrintRedacted(t *testing.T) {
	t.Parallel()
	entry := mail.RecipientEntry{Name: "Falcon Name", Address: "falcon@example.test"}
	recipients := mail.NewMessageRecipients([]mail.RecipientEntry{entry}, []mail.RecipientEntry{entry}, []mail.RecipientEntry{entry})
	content := mail.NewMessageContent(mail.NewMessageBody(mail.BodyTypeText, "Falcon body"), recipients)
	for name, value := range map[string]any{
		"entry":       entry,
		"entries":     []mail.RecipientEntry{entry},
		"addressee":   recipients.To()[0],
		"addressees":  recipients.To(),
		"recipients":  recipients,
		"content":     content,
		"content ptr": &content,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			redacttest.AssertHides(t, value, "Falcon", "falcon@example.test")
		})
	}
}
