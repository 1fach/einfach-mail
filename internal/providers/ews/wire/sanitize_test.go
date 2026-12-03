package wire

import "testing"

func TestSanitize(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, in, want string
	}{
		{name: "clean input unchanged", in: "<a>café &amp; &#x41;</a>", want: "<a>café &amp; &#x41;</a>"},
		{name: "hex nul", in: "a&#x0;b&#x00;c", want: "abc"},
		{name: "decimal nul", in: "a&#0;b&#00;c", want: "abc"},
		{name: "control references", in: "&#x1;&#8;&#x1f;&#xFFFE;&#xD800;", want: ""},
		{name: "legal whitespace references kept", in: "&#9;&#xA;&#13;", want: "&#9;&#xA;&#13;"},
		{name: "raw control bytes", in: "a\x00b\x0bc\x1fd\te", want: "abcd\te"},
		{name: "invalid utf-8 dropped", in: "a\xffb", want: "ab"},
		{name: "escaped reference untouched", in: "&amp;#x0;", want: "&amp;#x0;"},
		{name: "literal replacement char kept", in: "�", want: "�"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := string(Sanitize([]byte(tt.in))); got != tt.want {
				t.Fatalf("Sanitize(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
