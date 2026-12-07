package mail_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

func TestParseInferenceClassificationAcceptsOnlyFocusedAndOtherInAnyCase(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw  string
		want mail.InferenceClassification
		ok   bool
	}{
		{"focused", mail.InferenceClassificationFocused, true},
		{"other", mail.InferenceClassificationOther, true},
		{"Focused", mail.InferenceClassificationFocused, true},
		{"OTHER", mail.InferenceClassificationOther, true},
		{"fOcUsEd", mail.InferenceClassificationFocused, true},
		{" focused", 0, false},
		{"other ", 0, false},
		{"", 0, false},
		{"unknown", 0, false},
		{"focus", 0, false},
		{"others", 0, false},
	}
	for _, tc := range cases {
		got, ok := mail.ParseInferenceClassification(tc.raw)
		if ok != tc.ok || got != tc.want {
			t.Errorf("ParseInferenceClassification(%q) = (%v, %v), want (%v, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestInferenceClassificationZeroValueIsInvalid(t *testing.T) {
	t.Parallel()
	var zero mail.InferenceClassification
	if zero.Valid() {
		t.Fatal("the zero InferenceClassification must be invalid")
	}
	if _, ok := zero.Opposite(); ok {
		t.Fatal("an invalid classification has no opposite")
	}
	if !mail.InferenceClassificationFocused.Valid() || !mail.InferenceClassificationOther.Valid() {
		t.Fatal("Focused and Other are valid")
	}
	if mail.InferenceClassificationFocused == mail.InferenceClassificationOther {
		t.Fatal("Focused and Other are distinct")
	}
	if (mail.InferenceClassificationOther + 1).Valid() {
		t.Fatal("a value past Other must be invalid")
	}
}

func TestInferenceClassificationOppositeAndString(t *testing.T) {
	t.Parallel()
	if got, ok := mail.InferenceClassificationFocused.Opposite(); !ok || got != mail.InferenceClassificationOther {
		t.Errorf("Focused.Opposite() = (%v, %v), want Other", got, ok)
	}
	if got, ok := mail.InferenceClassificationOther.Opposite(); !ok || got != mail.InferenceClassificationFocused {
		t.Errorf("Other.Opposite() = (%v, %v), want Focused", got, ok)
	}
	if got := mail.InferenceClassificationFocused.String(); got != "Focused" {
		t.Errorf("Focused.String() = %q", got)
	}
	if got := mail.InferenceClassificationOther.String(); got != "Other" {
		t.Errorf("Other.String() = %q", got)
	}
	if got := mail.InferenceClassification(0).String(); got != "InferenceClassification(0)" {
		t.Errorf("zero String() = %q", got)
	}
	if got := mail.InferenceClassification(9).String(); got != "InferenceClassification(9)" {
		t.Errorf("String() = %q", got)
	}
}

func TestNewSenderClassificationOverrideValidatesItsParts(t *testing.T) {
	t.Parallel()
	valid := recipient(t, "sender@example.test")
	if _, err := mail.NewSenderClassificationOverride(mail.Recipient{}, shared.None[string](), mail.InferenceClassificationOther); !errors.Is(err, mail.ErrInvalidRecipient) {
		t.Errorf("zero sender error = %v, want ErrInvalidRecipient", err)
	}
	for _, bad := range []mail.InferenceClassification{0, 3} {
		if _, err := mail.NewSenderClassificationOverride(valid, shared.None[string](), bad); !errors.Is(err, mail.ErrInvalidInferenceClassification) {
			t.Errorf("classifyAs %d error = %v, want ErrInvalidInferenceClassification", bad, err)
		}
	}
	got, err := mail.NewSenderClassificationOverride(valid, shared.Some("Synthetic Sender"), mail.InferenceClassificationFocused)
	if err != nil {
		t.Fatalf("valid override: %v", err)
	}
	if got.Sender() != valid || got.ClassifyAs() != mail.InferenceClassificationFocused {
		t.Errorf("accessors returned %v / %v", got.Sender(), got.ClassifyAs())
	}
	if name, ok := got.DisplayName().Get(); !ok || name != "Synthetic Sender" {
		t.Errorf("DisplayName() = (%q, %v)", name, ok)
	}
}

func TestSenderClassificationOverrideCleansTheDisplayName(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
		want shared.Option[string]
	}{
		{"kept", "Synthetic Sender", shared.Some("Synthetic Sender")},
		{"trimmed", "  Synthetic Sender \t", shared.Some("Synthetic Sender")},
		{"empty dropped", "", shared.None[string]()},
		{"blank dropped", " \t ", shared.None[string]()},
		{"newline inside dropped", "Synthetic\nSender", shared.None[string]()},
		{"carriage return dropped", "Synthetic\rSender", shared.None[string]()},
		{"tab inside dropped", "Synthetic\tSender", shared.None[string]()},
		{"NUL dropped", "Synthetic\x00Sender", shared.None[string]()},
		{"DEL dropped", "Synthetic\x7fSender", shared.None[string]()},
		{"invalid UTF-8 dropped", "Synthetic\xffSender", shared.None[string]()},
		{"non-ASCII kept", "Synthétic Sénder", shared.Some("Synthétic Sénder")},
	}
	for _, tc := range cases {
		got, err := mail.NewSenderClassificationOverride(recipient(t, "sender@example.test"), shared.Some(tc.in), mail.InferenceClassificationOther)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got.DisplayName() != tc.want {
			t.Errorf("%s: DisplayName() = %v, want %v", tc.name, got.DisplayName(), tc.want)
		}
	}
	none, err := mail.NewSenderClassificationOverride(recipient(t, "sender@example.test"), shared.None[string](), mail.InferenceClassificationOther)
	if err != nil || none.DisplayName().IsSome() {
		t.Errorf("None display name = %v, %v", none.DisplayName(), err)
	}
}

func TestSenderClassificationOverrideRedactsUnderEveryVerb(t *testing.T) {
	t.Parallel()
	override, err := mail.NewSenderClassificationOverride(recipient(t, "private-sender@example.test"), shared.Some("Private Person"), mail.InferenceClassificationOther)
	if err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		for _, value := range []any{override, &override} {
			out := fmt.Sprintf(verb, value)
			if strings.Contains(out, "private-sender") || strings.Contains(out, "example.test") || strings.Contains(out, "Private") {
				t.Errorf("%s leaked a private value: %s", verb, out)
			}
		}
	}
	if !strings.Contains(override.String(), "Other") {
		t.Errorf("String() = %q, want the non-private classification visible", override.String())
	}
}

func TestMessageOriginClassificationSenderPrefersFromThenSender(t *testing.T) {
	t.Parallel()
	from := mailbox(t, "from@example.test")
	sender := mailbox(t, "sender@example.test")
	cases := []struct {
		name   string
		origin mail.MessageOrigin
		want   mail.Mailbox
		ok     bool
	}{
		{"from wins", mail.NewMessageOrigin(shared.Some(from), shared.Some(sender)), from, true},
		{"from only", mail.NewMessageOrigin(shared.Some(from), shared.None[mail.Mailbox]()), from, true},
		{"sender fallback", mail.NewMessageOrigin(shared.None[mail.Mailbox](), shared.Some(sender)), sender, true},
		{"neither", mail.NewMessageOrigin(shared.None[mail.Mailbox](), shared.None[mail.Mailbox]()), mail.Mailbox{}, false},
	}
	for _, tc := range cases {
		got, ok := tc.origin.ClassificationSender()
		if ok != tc.ok || got != tc.want {
			t.Errorf("%s: = (%v, %v), want (%v, %v)", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestMessageMetadataStartsWithUnknownInferenceClassification(t *testing.T) {
	t.Parallel()
	if syntheticMetadata(t).InferenceClassification().IsSome() {
		t.Error("new metadata reports a known classification, want unknown")
	}
}

func TestMessageMetadataWithInferenceClassificationSetsAndClears(t *testing.T) {
	t.Parallel()
	for _, want := range []mail.InferenceClassification{mail.InferenceClassificationFocused, mail.InferenceClassificationOther} {
		metadata := syntheticMetadata(t).WithInferenceClassification(shared.Some(want))
		if got, ok := metadata.InferenceClassification().Get(); !ok || got != want {
			t.Errorf("WithInferenceClassification(Some(%v)) = (%v, %v)", want, got, ok)
		}
	}
	cleared := syntheticMetadata(t).
		WithInferenceClassification(shared.Some(mail.InferenceClassificationOther)).
		WithInferenceClassification(shared.None[mail.InferenceClassification]())
	if cleared.InferenceClassification().IsSome() {
		t.Error("WithInferenceClassification(None) did not make the value unknown")
	}
}

func TestInferenceClassificationPatchKeepsSetsAndClears(t *testing.T) {
	t.Parallel()

	unchanged := syntheticMetadata(t).WithInferenceClassification(shared.Some(mail.InferenceClassificationFocused))
	unchanged.ApplyPatch(mail.MessageMetadataPatch{})
	if got, ok := unchanged.InferenceClassification().Get(); !ok || got != mail.InferenceClassificationFocused {
		t.Error("an unset patch field changed the classification")
	}

	replaced := syntheticMetadata(t).WithInferenceClassification(shared.Some(mail.InferenceClassificationFocused))
	var replace mail.MessageMetadataPatch
	replace.SetInferenceClassification(shared.Some(mail.InferenceClassificationOther))
	replaced.ApplyPatch(replace)
	if got, ok := replaced.InferenceClassification().Get(); !ok || got != mail.InferenceClassificationOther {
		t.Error("SetInferenceClassification(Some(Other)) did not replace the value")
	}

	cleared := syntheticMetadata(t).WithInferenceClassification(shared.Some(mail.InferenceClassificationFocused))
	var clear mail.MessageMetadataPatch
	clear.SetInferenceClassification(shared.None[mail.InferenceClassification]())
	cleared.ApplyPatch(clear)
	if cleared.InferenceClassification().IsSome() {
		t.Error("SetInferenceClassification(None) did not make the value unknown")
	}
}

func TestCompletePatchInferenceClassificationFollowsThePatch(t *testing.T) {
	t.Parallel()
	folder := folderReference(t, "account-1", "folder-1")
	cases := []struct {
		name string
		set  func(*mail.MessageMetadataPatch)
		want shared.Option[mail.InferenceClassification]
	}{
		{"unset stays unknown", func(*mail.MessageMetadataPatch) {}, shared.None[mail.InferenceClassification]()},
		{"focused", func(p *mail.MessageMetadataPatch) {
			p.SetInferenceClassification(shared.Some(mail.InferenceClassificationFocused))
		}, shared.Some(mail.InferenceClassificationFocused)},
		{"other", func(p *mail.MessageMetadataPatch) {
			p.SetInferenceClassification(shared.Some(mail.InferenceClassificationOther))
		}, shared.Some(mail.InferenceClassificationOther)},
		{"cleared", func(p *mail.MessageMetadataPatch) {
			p.SetInferenceClassification(shared.None[mail.InferenceClassification]())
		}, shared.None[mail.InferenceClassification]()},
	}
	for _, tc := range cases {
		patch := completePatch()
		tc.set(&patch)
		message, ok := patch.CompleteMessage(folder, messageID(t, "message-1"))
		if !ok {
			t.Fatalf("%s: complete patch did not create a message", tc.name)
		}
		if message.Metadata().InferenceClassification() != tc.want {
			t.Errorf("%s: classification = %v, want %v", tc.name, message.Metadata().InferenceClassification(), tc.want)
		}
	}
}
