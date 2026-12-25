package mail_test

import (
	"testing"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
)

// sanitizers are the two policies a quote passes: the display policy for the
// original, and the outgoing policy for the body that is sent.
var sanitizers = map[string]func(t *testing.T, raw string) string{
	"display": func(t *testing.T, raw string) string {
		t.Helper()
		display := appmail.PrepareMessageBodyForDisplay(domainmail.NewMessageBody(domainmail.BodyTypeHTML, raw))
		sanitized, ok := display.HTML()
		if !ok {
			t.Fatal("no sanitized html")
		}
		return sanitized.HTML()
	},
	"outgoing": func(t *testing.T, raw string) string {
		t.Helper()
		body, err := appmail.SanitizeOutgoingHTML(raw, "plain")
		if err != nil {
			t.Fatal(err)
		}
		return body.HTML()
	},
}

func TestBothPoliciesKeepTablesAndTheOtherHarmlessTextTagsWithoutAttributes(t *testing.T) {
	t.Parallel()
	const markup = `<table><caption>c</caption><thead><tr><th>h</th></tr></thead><tbody><tr><td>d</td></tr></tbody>` +
		`<tfoot><tr><td>f</td></tr></tfoot></table>` +
		`<p><span>s</span> <small>m</small> H<sub>2</sub>O x<sup>2</sup> <q>q</q> <ins>i</ins> <kbd>k</kbd></p>` +
		`<dl><dt>t</dt><dd>d</dd></dl>`
	const withAttributes = `<table class="c" style="width:1px" border="1" onclick="x()" bgcolor="red" width="9">` +
		`<caption id="i">c</caption><thead><tr><th colspan="2" rowspan="2" align="left">h</th></tr></thead>` +
		`<tbody><tr style="x"><td valign="top" class="y">d</td></tr></tbody><tfoot><tr><td>f</td></tr></tfoot></table>` +
		`<p><span style="color:red" class="z">s</span> <small title="t">m</small> H<sub lang="en">2</sub>O x<sup>2</sup> ` +
		`<q cite="https://example.test">q</q> <ins datetime="2030-01-01">i</ins> <kbd>k</kbd></p>` +
		`<dl><dt>t</dt><dd>d</dd></dl>`
	for name, through := range sanitizers {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := through(t, markup); got != markup {
				t.Errorf("tags lost:\n%q\nwant\n%q", got, markup)
			}
			if got := through(t, withAttributes); got != markup {
				t.Errorf("attributes kept:\n%q\nwant\n%q", got, markup)
			}
		})
	}
}

func TestBothPoliciesKeepOnlyATextDirectionOnABlock(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ in, want string }{
		"ltr on a paragraph":     {`<p dir="ltr">a</p>`, `<p dir="ltr">a</p>`},
		"rtl on a paragraph":     {`<p dir="rtl">a</p>`, `<p dir="rtl">a</p>`},
		"auto on a paragraph":    {`<p dir="auto">a</p>`, `<p dir="auto">a</p>`},
		"upper case":             {`<p dir="RTL">a</p>`, `<p dir="RTL">a</p>`},
		"div":                    {`<div dir="rtl">a</div>`, `<div dir="rtl">a</div>`},
		"blockquote":             {`<blockquote dir="auto">a</blockquote>`, `<blockquote dir="auto">a</blockquote>`},
		"list and item":          {`<ul dir="rtl"><li dir="ltr">a</li></ul>`, `<ul dir="rtl"><li dir="ltr">a</li></ul>`},
		"ordered list":           {`<ol dir="rtl"><li>a</li></ol>`, `<ol dir="rtl"><li>a</li></ol>`},
		"heading":                {`<h3 dir="rtl">a</h3>`, `<h3 dir="rtl">a</h3>`},
		"preformatted":           {`<pre dir="ltr">a</pre>`, `<pre dir="ltr">a</pre>`},
		"table and cells":        {`<table dir="rtl"><tr><td dir="auto">a</td><th dir="ltr">b</th></tr></table>`, `<table dir="rtl"><tr><td dir="auto">a</td><th dir="ltr">b</th></tr></table>`},
		"definition list":        {`<dl dir="rtl"><dt dir="ltr">a</dt><dd dir="auto">b</dd></dl>`, `<dl dir="rtl"><dt dir="ltr">a</dt><dd dir="auto">b</dd></dl>`},
		"other value":            {`<p dir="sideways">a</p>`, `<p>a</p>`},
		"empty value":            {`<p dir="">a</p>`, `<p>a</p>`},
		"no value":               {`<p dir>a</p>`, `<p>a</p>`},
		"value with a suffix":    {`<p dir="rtl ">a</p>`, `<p>a</p>`},
		"value with a prefix":    {`<p dir=" rtl">a</p>`, `<p>a</p>`},
		"two values":             {`<p dir="rtl ltr">a</p>`, `<p>a</p>`},
		"value with a style":     {`<p dir="rtl;color:red">a</p>`, `<p>a</p>`},
		"value that closes":      {`<p dir="rtl&quot; onclick=&quot;x()">a</p>`, `<p>a</p>`},
		"value that is a script": {`<p dir="javascript:x()">a</p>`, `<p>a</p>`},
		"inline span":            {`<p><span dir="rtl">a</span></p>`, `<p><span>a</span></p>`},
		"inline bold":            {`<p><b dir="rtl">a</b></p>`, `<p><b>a</b></p>`},
		"link":                   {`<p><a dir="rtl" href="https://example.test/">a</a></p>`, `<p><a href="https://example.test/">a</a></p>`},
		"row":                    {`<table><tr dir="rtl"><td>a</td></tr></table>`, `<table><tr><td>a</td></tr></table>`},
		"line break":             {`<p>a<br dir="rtl">b</p>`, `<p>a<br>b</p>`},
		"direction as a style":   {`<p style="direction:rtl" dir="rtl">a</p>`, `<p dir="rtl">a</p>`},
		"element that is gone":   {`<p>a</p><img dir="rtl" src="https://example.test/x.png">`, `<p>a</p>`},
		"bdo is not allowed":     {`<p><bdo dir="rtl">a</bdo></p>`, `<p>a</p>`},
		"body and html":          {`<html dir="rtl"><body dir="rtl"><p>a</p></body></html>`, `<p>a</p>`},
	} {
		for policy, through := range sanitizers {
			t.Run(policy+"/"+name, func(t *testing.T) {
				t.Parallel()
				if got := through(t, tc.in); got != tc.want {
					t.Errorf("sanitized %q\n = %q\nwant %q", tc.in, got, tc.want)
				}
			})
		}
	}
}

func TestBothPoliciesKeepOnlyTheStartOfANumberedList(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ in, want string }{
		"start":                    {`<ol start="5"><li>a</li></ol>`, `<ol start="5"><li>a</li></ol>`},
		"start of zero":            {`<ol start="0"><li>a</li></ol>`, `<ol start="0"><li>a</li></ol>`},
		"largest start":            {`<ol start="999999"><li>a</li></ol>`, `<ol start="999999"><li>a</li></ol>`},
		"one digit too many":       {`<ol start="1000000"><li>a</li></ol>`, `<ol><li>a</li></ol>`},
		"negative":                 {`<ol start="-1"><li>a</li></ol>`, `<ol><li>a</li></ol>`},
		"not a number":             {`<ol start="5x"><li>a</li></ol>`, `<ol><li>a</li></ol>`},
		"with a space":             {`<ol start=" 5"><li>a</li></ol>`, `<ol><li>a</li></ol>`},
		"empty":                    {`<ol start=""><li>a</li></ol>`, `<ol><li>a</li></ol>`},
		"closing the attribute":    {`<ol start="5&quot; onclick=&quot;x()"><li>a</li></ol>`, `<ol><li>a</li></ol>`},
		"reversed":                 {`<ol reversed><li>a</li></ol>`, `<ol><li>a</li></ol>`},
		"type":                     {`<ol type="a"><li>a</li></ol>`, `<ol><li>a</li></ol>`},
		"value of an item":         {`<ol><li value="9">a</li></ol>`, `<ol><li>a</li></ol>`},
		"start on a bulleted list": {`<ul start="5"><li>a</li></ul>`, `<ul><li>a</li></ul>`},
		"start on an item":         {`<ol><li start="5">a</li></ol>`, `<ol><li>a</li></ol>`},
		"start on a paragraph":     {`<p start="5">a</p>`, `<p>a</p>`},
	} {
		for policy, through := range sanitizers {
			t.Run(policy+"/"+name, func(t *testing.T) {
				t.Parallel()
				if got := through(t, tc.in); got != tc.want {
					t.Errorf("sanitized %q\n = %q\nwant %q", tc.in, got, tc.want)
				}
			})
		}
	}
}
