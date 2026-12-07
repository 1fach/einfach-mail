package mail_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

func categoryName(t *testing.T, raw string) mail.CategoryName {
	t.Helper()
	name, err := mail.ParseCategoryName(raw)
	if err != nil {
		t.Fatalf("synthetic category name %q: %v", raw, err)
	}
	return name
}

func categoryNames(t *testing.T, raws ...string) []mail.CategoryName {
	t.Helper()
	names := make([]mail.CategoryName, 0, len(raws))
	for _, raw := range raws {
		names = append(names, categoryName(t, raw))
	}
	return names
}

func TestParseCategoryColorAcceptsNoneAndPresetsInAnyCaseWithoutTrimming(t *testing.T) {
	t.Parallel()
	if got, ok := mail.ParseCategoryColor("none"); !ok || got != mail.CategoryColorNone {
		t.Fatalf("ParseCategoryColor(none) = (%v, %v)", got, ok)
	}
	for i := 0; i <= 24; i++ {
		for _, raw := range []string{fmt.Sprintf("preset%d", i), fmt.Sprintf("PRESET%d", i), fmt.Sprintf("Preset%d", i)} {
			got, ok := mail.ParseCategoryColor(raw)
			if !ok || !got.Valid() {
				t.Fatalf("ParseCategoryColor(%q) = (%v, %v)", raw, got, ok)
			}
			if index, isPreset := got.PresetIndex(); !isPreset || index != i {
				t.Fatalf("PresetIndex of %q = (%d, %v), want (%d, true)", raw, index, isPreset, i)
			}
			if got.WireName() != fmt.Sprintf("preset%d", i) {
				t.Fatalf("WireName of %q = %q", raw, got.WireName())
			}
		}
	}
	for _, raw := range []string{"", " none", "none ", "preset25", "preset-1", "preset", "preset01", "red", "preset 1", "None\n"} {
		got, ok := mail.ParseCategoryColor(raw)
		if ok || got != mail.CategoryColorNone {
			t.Errorf("ParseCategoryColor(%q) = (%v, %v), want (None, false)", raw, got, ok)
		}
	}
}

func TestCategoryColorNoneAndInvalidValues(t *testing.T) {
	t.Parallel()
	var zero mail.CategoryColor
	if zero != mail.CategoryColorNone || !zero.Valid() || zero.WireName() != "none" || zero.String() != "none" {
		t.Fatalf("zero color = %v, valid %v, wire %q", zero, zero.Valid(), zero.WireName())
	}
	if index, ok := mail.CategoryColorNone.PresetIndex(); ok || index != -1 {
		t.Fatalf("None PresetIndex = (%d, %v), want (-1, false)", index, ok)
	}
	past := mail.CategoryColorPreset24 + 1
	if past.Valid() || past.WireName() != "" {
		t.Fatalf("a value past preset24 must be invalid, got valid=%v wire=%q", past.Valid(), past.WireName())
	}
	if index, ok := past.PresetIndex(); ok || index != -1 {
		t.Fatalf("invalid PresetIndex = (%d, %v)", index, ok)
	}
	if mail.CategoryColor(-1).Valid() {
		t.Fatal("a negative color must be invalid")
	}
	if !strings.Contains(past.String(), "CategoryColor(") {
		t.Fatalf("invalid String() = %q", past.String())
	}
	if mail.CategoryColorPreset0 == mail.CategoryColorNone {
		t.Fatal("preset0 is not none")
	}
}

func TestParseCategoryNameValidatesAndTrims(t *testing.T) {
	t.Parallel()
	name, err := mail.ParseCategoryName("  Quarterly Review é ")
	if err != nil || name.Value() != "Quarterly Review é" {
		t.Fatalf("ParseCategoryName = (%q, %v)", name.Value(), err)
	}
	if _, err := mail.ParseCategoryName(strings.Repeat("é", mail.MaxCategoryNameRunes)); err != nil {
		t.Fatalf("a name of exactly MaxCategoryNameRunes runes must be accepted: %v", err)
	}
	rejected := map[string]string{
		"empty":          "",
		"spaces":         "   ",
		"too long":       strings.Repeat("a", mail.MaxCategoryNameRunes+1),
		"invalid utf8":   "ab\xffcd",
		"nul":            "a\x00b",
		"tab":            "a\tb",
		"newline":        "a\nb",
		"del":            "a\x7fb",
		"c1":             "a\u0085b",
		"c1 upper":       "a\u009fb",
		"line separator": "a b",
		"para separator": "a b",
		"lre":            "a‪b",
		"rlo":            "a‮b",
		"lri":            "a⁦b",
		"pdi":            "a⁩b",
		"lrm":            "a‎b",
		"rlm":            "a‏b",
		"alm":            "a؜b",
	}
	for label, raw := range rejected {
		if got, err := mail.ParseCategoryName(raw); !errors.Is(err, mail.ErrInvalidCategoryName) || got.Value() != "" {
			t.Errorf("%s: ParseCategoryName = (%q, %v), want ErrInvalidCategoryName", label, got.Value(), err)
		}
	}
}

func TestCategoryNameEqualFoldAndRedaction(t *testing.T) {
	t.Parallel()
	a := categoryName(t, "Project Falcon")
	b := categoryName(t, "project FALCON")
	if !a.EqualFold(b) || a.EqualFold(categoryName(t, "Project Hawk")) {
		t.Fatal("EqualFold must ignore case only")
	}
	redacttest.AssertHides(t, a, "Project", "Falcon")
	redacttest.AssertHides(t, []mail.CategoryName{a, b}, "Project", "Falcon")
	if got := a.GoString(); got != "CategoryName(<redacted>)" {
		t.Fatalf("GoString() = %q", got)
	}
	if !strings.Contains(a.String(), shared.Redacted) {
		t.Fatalf("String() = %q is not redacted", a.String())
	}
	var zero mail.CategoryName
	if zero.Value() != "" {
		t.Fatal("the zero CategoryName is empty")
	}
}

func TestNewMasterCategoryValidatesAndRedacts(t *testing.T) {
	t.Parallel()
	name := categoryName(t, "Project Falcon")
	category, err := mail.NewMasterCategory("synthetic-category-id", name, mail.CategoryColorPreset3)
	if err != nil {
		t.Fatalf("NewMasterCategory: %v", err)
	}
	if category.ID() != "synthetic-category-id" || !category.DisplayName().EqualFold(name) || category.Color() != mail.CategoryColorPreset3 {
		t.Fatalf("accessors returned %q %v %v", category.ID(), category.DisplayName(), category.Color())
	}
	redacttest.AssertHides(t, category, "synthetic-category-id", "Project", "Falcon")
	if got := category.GoString(); strings.Contains(got, "synthetic") || strings.Contains(got, "Falcon") {
		t.Fatalf("GoString() = %q leaks", got)
	}
	bad := []struct {
		label string
		id    string
		name  mail.CategoryName
		color mail.CategoryColor
	}{
		{"empty id", "", name, mail.CategoryColorNone},
		{"blank id", "   ", name, mail.CategoryColorNone},
		{"long id", strings.Repeat("a", 513), name, mail.CategoryColorNone},
		{"control id", "a\x00b", name, mail.CategoryColorNone},
		{"newline id", "a\nb", name, mail.CategoryColorNone},
		{"invalid utf8 id", "a\xffb", name, mail.CategoryColorNone},
		{"zero name", "id", mail.CategoryName{}, mail.CategoryColorNone},
		{"invalid color", "id", name, mail.CategoryColorPreset24 + 1},
	}
	for _, tc := range bad {
		if _, err := mail.NewMasterCategory(tc.id, tc.name, tc.color); !errors.Is(err, mail.ErrInvalidMasterCategory) {
			t.Errorf("%s: err = %v, want ErrInvalidMasterCategory", tc.label, err)
		}
	}
	if _, err := mail.NewMasterCategory(strings.Repeat("a", 512), name, mail.CategoryColorNone); err != nil {
		t.Fatalf("a 512-byte id must be accepted: %v", err)
	}
}

func TestNormalizeCategoriesDeduplicatesCaseInsensitivelyKeepingFirstCasingAndOrder(t *testing.T) {
	t.Parallel()
	got, err := mail.NormalizeCategories(categoryNames(t, "Work", "urgent", "WORK", "Urgent", "Home"))
	if err != nil {
		t.Fatalf("NormalizeCategories: %v", err)
	}
	var values []string
	for _, name := range got {
		values = append(values, name.Value())
	}
	if strings.Join(values, ",") != "Work,urgent,Home" {
		t.Fatalf("normalized = %v", values)
	}
	empty, err := mail.NormalizeCategories(nil)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("NormalizeCategories(nil) = (%#v, %v), want a non-nil empty slice", empty, err)
	}
}

func TestNormalizeCategoriesBoundsAndRejectsZeroNames(t *testing.T) {
	t.Parallel()
	var many []string
	for i := 0; i < mail.MaxMessageCategories; i++ {
		many = append(many, fmt.Sprintf("c%d", i))
	}
	if got, err := mail.NormalizeCategories(categoryNames(t, many...)); err != nil || len(got) != mail.MaxMessageCategories {
		t.Fatalf("exactly MaxMessageCategories must pass: (%d, %v)", len(got), err)
	}
	over := categoryNames(t, append(many, "one-more")...)
	if _, err := mail.NormalizeCategories(over); !errors.Is(err, mail.ErrTooManyCategories) {
		t.Fatalf("err = %v, want ErrTooManyCategories", err)
	}
	dupesOnly := categoryNames(t, append(many, "C0", "C1")...)
	if got, err := mail.NormalizeCategories(dupesOnly); err != nil || len(got) != mail.MaxMessageCategories {
		t.Fatalf("duplicates must not count toward the cap: (%d, %v)", len(got), err)
	}
	if _, err := mail.NormalizeCategories([]mail.CategoryName{{}}); !errors.Is(err, mail.ErrInvalidCategoryName) {
		t.Fatalf("a zero name: err = %v, want ErrInvalidCategoryName", err)
	}
	input := categoryNames(t, "A", "a")
	if _, err := mail.NormalizeCategories(input); err != nil || len(input) != 2 {
		t.Fatalf("the input must be left alone: %v", err)
	}
}

func TestEqualCategorySetsCaseInsensitive(t *testing.T) {
	t.Parallel()
	cases := []struct {
		label string
		a, b  []string
		want  bool
	}{
		{"both empty", nil, []string{}, true},
		{"reordered and recased", []string{"Work", "Home"}, []string{"home", "WORK"}, true},
		{"duplicates ignored", []string{"Work", "work"}, []string{"WORK"}, true},
		{"extra on right", []string{"Work"}, []string{"Work", "Home"}, false},
		{"extra on left", []string{"Work", "Home"}, []string{"Work"}, false},
		{"different", []string{"Work"}, []string{"Home"}, false},
		{"empty vs one", nil, []string{"Work"}, false},
		{"duplicate hides missing", []string{"Work", "Work"}, []string{"Work", "Home"}, false},
	}
	for _, tc := range cases {
		if got := mail.EqualCategorySetsCaseInsensitive(categoryNames(t, tc.a...), categoryNames(t, tc.b...)); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.label, got, tc.want)
		}
	}
}

func categoryMetadata(t *testing.T) mail.MessageMetadata {
	t.Helper()
	origin := mail.NewMessageOrigin(shared.Some(mailbox(t, "sender@example.test")), shared.None[mail.Mailbox]())
	return mail.NewMessageMetadata(origin, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), mail.ReadStateUnread)
}

func TestMessageMetadataCategoriesDistinguishUnknownFromNone(t *testing.T) {
	t.Parallel()
	metadata := categoryMetadata(t)
	if _, ok := metadata.Categories().Get(); ok {
		t.Fatal("new metadata has unknown categories")
	}
	none := metadata.WithCategories(shared.Some([]mail.CategoryName{}))
	if got, ok := none.Categories().Get(); !ok || len(got) != 0 {
		t.Fatalf("Some(empty) = (%v, %v), want known none", got, ok)
	}
	some := metadata.WithCategories(shared.Some(categoryNames(t, "Work", "Home")))
	if got, ok := some.Categories().Get(); !ok || len(got) != 2 || got[0].Value() != "Work" {
		t.Fatalf("Some(list) = (%v, %v)", got, ok)
	}
}

func TestMessageMetadataCategoriesCannotBeAliased(t *testing.T) {
	t.Parallel()
	input := categoryNames(t, "Work", "Home")
	metadata := categoryMetadata(t).WithCategories(shared.Some(input))
	input[0] = categoryName(t, "Mutated")
	first, _ := metadata.Categories().Get()
	if first[0].Value() != "Work" {
		t.Fatal("WithCategories must copy its input")
	}
	first[1] = categoryName(t, "Mutated")
	second, _ := metadata.Categories().Get()
	if second[1].Value() != "Home" {
		t.Fatal("Categories must return a fresh copy")
	}
}

func TestMessageMetadataPatchSetsCategoriesOnlyWhenSet(t *testing.T) {
	t.Parallel()
	metadata := categoryMetadata(t).WithCategories(shared.Some(categoryNames(t, "Work")))
	var untouched mail.MessageMetadataPatch
	metadata.ApplyPatch(untouched)
	if got, ok := metadata.Categories().Get(); !ok || len(got) != 1 {
		t.Fatalf("an unset patch must leave categories alone: (%v, %v)", got, ok)
	}
	input := categoryNames(t, "Home")
	var patch mail.MessageMetadataPatch
	patch.SetCategories(shared.Some(input))
	input[0] = categoryName(t, "Mutated")
	metadata.ApplyPatch(patch)
	got, _ := metadata.Categories().Get()
	if len(got) != 1 || got[0].Value() != "Home" {
		t.Fatalf("patched categories = %v", got)
	}
	got[0] = categoryName(t, "Mutated")
	if again, _ := metadata.Categories().Get(); again[0].Value() != "Home" {
		t.Fatal("applying a patch must copy its categories")
	}
	var cleared mail.MessageMetadataPatch
	cleared.SetCategories(shared.None[[]mail.CategoryName]())
	metadata.ApplyPatch(cleared)
	if _, ok := metadata.Categories().Get(); ok {
		t.Fatal("setting None must make categories unknown")
	}
	var emptied mail.MessageMetadataPatch
	emptied.SetCategories(shared.Some([]mail.CategoryName{}))
	metadata.ApplyPatch(emptied)
	if got, ok := metadata.Categories().Get(); !ok || len(got) != 0 {
		t.Fatalf("Some(empty) must be known none: (%v, %v)", got, ok)
	}
}

func TestMessageMetadataCategoriesStayRedacted(t *testing.T) {
	t.Parallel()
	metadata := categoryMetadata(t).WithCategories(shared.Some(categoryNames(t, "Project Falcon")))
	redacttest.AssertHides(t, metadata, "Project", "Falcon")
	var patch mail.MessageMetadataPatch
	patch.SetCategories(shared.Some(categoryNames(t, "Project Falcon")))
	redacttest.AssertHides(t, patch, "Project", "Falcon")
}

func TestCompleteMessageCarriesCategories(t *testing.T) {
	t.Parallel()
	var patch mail.MessageMetadataPatch
	patch.SetSubject(shared.Some("synthetic subject"))
	patch.SetFrom(shared.Some(mailbox(t, "sender@example.test")))
	patch.SetSender(shared.None[mail.Mailbox]())
	patch.SetReceivedAt(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	patch.SetReadState(mail.ReadStateRead)
	patch.SetCategories(shared.Some(categoryNames(t, "Work")))
	message, ok := patch.CompleteMessage(folderReference(t, "acct-1", "inbox"), messageID(t, "m1"))
	if !ok {
		t.Fatal("complete patch must build a message")
	}
	if got, ok := message.Metadata().Categories().Get(); !ok || len(got) != 1 {
		t.Fatalf("categories = (%v, %v)", got, ok)
	}
}
