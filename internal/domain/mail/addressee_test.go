package mail_test

import (
	"errors"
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

func TestNewMessageRecipientsTreatsAnInvisibleNameAsEmpty(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		name        string
		wantName    string
		wantVisible bool
	}{
		"zero-width space":         {"\u200b", "", false},
		"zero-width joiner alone":  {"\u200d", "", false},
		"zero-width non-joiner":    {"\u200c\u200c", "", false},
		"byte order mark":          {"\ufeff", "", false},
		"word joiner":              {"\u2060", "", false},
		"tag characters":           {"\U000E0041\U000E0042", "", false},
		"deprecated format":        {"\u206a\u206b", "", false},
		"interlinear annotation":   {"\ufff9\ufffa\ufffb", "", false},
		"soft hyphen":              {"\u00ad", "", false},
		"hangul filler":            {"\u3164", "", false},
		"halfwidth hangul filler":  {"\uffa0", "", false},
		"hangul choseong filler":   {"\u115f\u1160", "", false},
		"braille blank":            {"\u2800", "", false},
		"combining marks alone":    {"\u0301\u0302", "", false},
		"mixed invisible":          {"\u200b\u3164\u0301\u00ad", "", false},
		"no-break space":           {"\u00a0\u00a0", "", false},
		"joiner inside a name":     {"A\u200dB", "A\u200dB", true},
		"family emoji with joiner": {"\U0001F468\u200d\U0001F469\u200d\U0001F467", "\U0001F468\u200d\U0001F469\u200d\U0001F467", true},
		"zero-width around a name": {"\u200bAda\u200b", "\u200bAda\u200b", true},
		"combined letter":          {"e\u0301", "e\u0301", true},
		"digits":                   {"007", "007", true},
		"punctuation":              {"?", "?", true},
		"symbol":                   {"\u2605", "\u2605", true},
		"script that needs joiner": {"\u0915\u094d\u200d\u0937", "\u0915\u094d\u200d\u0937", true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			alone := mail.NewMessageRecipients([]mail.RecipientEntry{{Name: tc.name}}, nil, nil)
			if tc.wantVisible {
				if got := alone.To(); len(got) != 1 || got[0].Name() != tc.wantName || alone.Unlisted() != 0 {
					t.Errorf("name %q: listed %d, unlisted %d, want it listed as %q", tc.name, len(got), alone.Unlisted(), tc.wantName)
				}
				return
			}
			if len(alone.To()) != 0 || alone.Unlisted() != 1 {
				t.Errorf("name %q without an address: listed %d, unlisted %d, want it unlisted", tc.name, len(alone.To()), alone.Unlisted())
			}
			withAddress := mail.NewMessageRecipients([]mail.RecipientEntry{{Name: tc.name, Address: "ada@example.test"}}, nil, nil)
			got := withAddress.To()
			if len(got) != 1 || got[0].Name() != "" || !got[0].Address().IsSome() {
				t.Errorf("name %q with an address: want the address with an empty name", tc.name)
			}
		})
	}
}

// The Address Book keeps showing what SanitizeDisplayName returns.
func TestSanitizeDisplayNameStillKeepsInvisibleCharacters(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"A\u200bB", "\u200b", "\ufeffAda", "\u3164", "A\u00adB"} {
		if got := mail.SanitizeDisplayName(raw); got != raw {
			t.Errorf("SanitizeDisplayName(%q) = %q, want it unchanged", raw, got)
		}
	}
}

func TestRestoreMessageRecipients(t *testing.T) {
	t.Parallel()
	to := []mail.RecipientEntry{{Name: "Ada Lin", Address: "ada@example.test"}}
	cc := []mail.RecipientEntry{{Name: "Name Only"}, {Address: "addr@example.test"}}

	restored, err := mail.RestoreMessageRecipients(to, cc, nil, 7)
	if err != nil {
		t.Fatalf("RestoreMessageRecipients() error = %v", err)
	}
	if got := restored.Unlisted(); got != 7 {
		t.Errorf("Unlisted() = %d, want 7", got)
	}
	if len(restored.To()) != 1 || len(restored.Cc()) != 2 || len(restored.Bcc()) != 0 {
		t.Errorf("lists = (%d, %d, %d), want (1, 2, 0)", len(restored.To()), len(restored.Cc()), len(restored.Bcc()))
	}

	invalid := map[string]struct {
		to       []mail.RecipientEntry
		unlisted int
	}{
		"negative unlisted":      {to, -1},
		"entry with nothing":     {[]mail.RecipientEntry{{}}, 0},
		"invisible name only":    {[]mail.RecipientEntry{{Name: "\u200b\u200d"}}, 0},
		"over the cap":           {entries("cap", mail.MaxListedRecipients+1), 0},
		"legacy address no name": {[]mail.RecipientEntry{{Address: "/O=EXAMPLE/CN=ADA"}}, 0},
	}
	for name, tc := range invalid {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := mail.RestoreMessageRecipients(tc.to, nil, nil, tc.unlisted)
			if !errors.Is(err, mail.ErrInvalidMessageRecipients) {
				t.Fatalf("RestoreMessageRecipients() error = %v, want ErrInvalidMessageRecipients", err)
			}
		})
	}

	full, err := mail.RestoreMessageRecipients(entries("full", mail.MaxListedRecipients), nil, nil, 0)
	if err != nil || len(full.To()) != mail.MaxListedRecipients {
		t.Fatalf("a list at the cap = (%d, %v), want it restored", len(full.To()), err)
	}
}

// An address is listed for display, so one that holds a character that reorders
// or hides text is no address. ParseRecipient still accepts it, because sending,
// reply all and the stored recovery markers use that parser and must not change.
func TestNewMessageRecipientsDropsAnAddressThatReordersOrHidesText(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"right-to-left override":     "\u202etset.knab@oec",
		"left-to-right isolate":      "ceo\u2066@bank.test",
		"pop directional isolate":    "ceo@bank\u2069.test",
		"right-to-left mark":         "ceo\u200f@bank.test",
		"arabic letter mark":         "ceo\u061c@bank.test",
		"zero-width space":           "ceo\u200b@bank.test",
		"zero-width joiner":          "ceo@bank\u200d.test",
		"byte order mark":            "\ufeffceo@bank.test",
		"soft hyphen":                "ceo@ba\u00adnk.test",
		"tag character":              "ceo@bank.test\U000E0041",
		"word joiner":                "ceo\u2060@bank.test",
		"no-break space":             "ceo\u00a0@bank.test",
		"ideographic space":          "ceo@bank\u3000.test",
		"hangul filler":              "ceo\u3164@bank.test",
		"halfwidth hangul filler":    "ceo\uffa0@bank.test",
		"line separator":             "ceo\u2028@bank.test",
		"next line control":          "ceo\u0085@bank.test",
		"left-to-right embedding":    "ceo\u202a@bank.test",
		"annotation anchor (format)": "ceo\ufff9@bank.test",
		"quoted ASCII space":         `"john\ smith"@example.test`,
		// Refused on purpose. They cannot reorder text, but they hide, and a
		// later change may allow them between letters of a script that needs them.
		"zero-width non-joiner in Persian": "می\u200cخواهم@example.test",
		"zero-width joiner in Malayalam":   "ക്\u200dക@example.test",
	}
	for name, address := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := mail.ParseRecipient(address); err != nil {
				t.Fatalf("ParseRecipient rejects %q (%v), so the case proves nothing here", address, err)
			}
			named := mail.NewMessageRecipients([]mail.RecipientEntry{{Name: "Ada Lin", Address: address}}, nil, nil).To()
			if len(named) != 1 || named[0].Name() != "Ada Lin" || named[0].Address().IsSome() {
				t.Errorf("address %q with a name: want the name and no address", address)
			}
			alone := mail.NewMessageRecipients([]mail.RecipientEntry{{Address: address}}, nil, nil)
			if len(alone.To()) != 0 || alone.Unlisted() != 1 {
				t.Errorf("address %q without a name: listed %d, unlisted %d, want it unlisted", address, len(alone.To()), alone.Unlisted())
			}
		})
	}
}

func TestNewMessageRecipientsKeepsAnAddressWithVisibleNonASCIIText(t *testing.T) {
	t.Parallel()
	for _, address := range []string{"jörg@example.test", "李雷@example.test", "ada@bücher.test"} {
		got := mail.NewMessageRecipients([]mail.RecipientEntry{{Address: address}}, nil, nil).To()
		if len(got) != 1 || !got[0].Address().IsSome() {
			t.Errorf("address %q: want it listed", address)
		}
	}
}

func TestParseRecipientStillAcceptsWhatTheListDropsForDisplay(t *testing.T) {
	t.Parallel()
	if _, err := mail.ParseRecipient("\u202etset.knab@oec"); err != nil {
		t.Fatalf("ParseRecipient() error = %v, want it unchanged for sending and recovery markers", err)
	}
}

// A cache written before an address was dropped for display holds it. Reading
// it back through RestoreMessageRecipients no longer returns what was stored,
// which the cache's round-trip check reports as a value that does not decode, so
// the message is read as never opened and the next online open fetches it again.
func TestRestoreMessageRecipientsDoesNotReturnAStoredAddressThatHidesText(t *testing.T) {
	t.Parallel()
	const spoofed = "\u202etset.knab@oec"
	_, err := mail.RestoreMessageRecipients([]mail.RecipientEntry{{Address: spoofed}}, nil, nil, 0)
	if !errors.Is(err, mail.ErrInvalidMessageRecipients) {
		t.Errorf("an address alone: error = %v, want ErrInvalidMessageRecipients", err)
	}
	restored, err := mail.RestoreMessageRecipients([]mail.RecipientEntry{{Name: "Ada Lin", Address: spoofed}}, nil, nil, 0)
	if err != nil {
		t.Fatalf("a name with the address: error = %v", err)
	}
	if to := restored.To(); len(to) != 1 || to[0].Address().IsSome() {
		t.Error("a name with the address: the stored address came back, so the cache would keep showing it")
	}
}

// A quoted local part may hold an at sign, as in "ceo@bank.test-----"@evil.test,
// which a cut of the drawn text turns into one at bank.test. The look-alikes of
// the at sign count too.
func TestNewMessageRecipientsDropsAnAddressWhoseLocalPartHoldsAnAtSign(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		address string
		kept    bool
	}{
		"plain at sign":               {`"ceo@bank.test-----"@evil.test`, false},
		"full-width at sign":          {"\"ceo\uFF20bank.test\"@evil.test", false},
		"small at sign":               {"\"ceo\uFE6Bbank.test\"@evil.test", false},
		"at sign at the end":          {`"ceo@"@evil.test`, false},
		"quoted without an at sign":   {`"two..dots"@example.test`, true},
		"quoted with a space escaped": {`"john\ smith"@example.test`, false},
		"plain address":               {"ada@example.test", true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := mail.ParseRecipient(tc.address); err != nil {
				t.Fatalf("ParseRecipient rejects %q (%v), so the case proves nothing here", tc.address, err)
			}
			named := mail.NewMessageRecipients([]mail.RecipientEntry{{Name: "Ada Lin", Address: tc.address}}, nil, nil).To()
			if len(named) != 1 || named[0].Name() != "Ada Lin" || named[0].Address().IsSome() != tc.kept {
				t.Errorf("address %q with a name: kept = %v, want %v", tc.address, len(named) == 1 && named[0].Address().IsSome(), tc.kept)
			}
			alone := mail.NewMessageRecipients([]mail.RecipientEntry{{Address: tc.address}}, nil, nil)
			if kept := len(alone.To()) == 1; kept != tc.kept || (!tc.kept && alone.Unlisted() != 1) {
				t.Errorf("address %q alone: listed %d, unlisted %d, want kept = %v", tc.address, len(alone.To()), alone.Unlisted(), tc.kept)
			}
		})
	}
}
