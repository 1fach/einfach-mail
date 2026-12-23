package wire

import "strings"

// AQSPhrase turns user text into one Advanced Query Syntax phrase in double
// quotes, followed by *. The result is false when no text is left.
//
// AQS documents no escape for a double quote inside a phrase, so quotes and
// backslashes become spaces and the phrase can never end early. * is defined
// only after the closing quote, so a * in the text becomes a space too. Inside
// the quotes from:, OR, parentheses and .. are phrase text, not operators. The
// trailing * is the documented ordered prefix match, so a typed word prefix
// finds its words. The caller sends the result as element text, which
// encoding/xml escapes.
// https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/how-to-perform-an-aqs-search-by-using-ews-in-exchange
func AQSPhrase(text string) (string, bool) {
	words := strings.Fields(strings.NewReplacer(`"`, " ", `\`, " ", `*`, " ").Replace(text))
	if len(words) == 0 {
		return "", false
	}
	return `"` + strings.Join(words, " ") + `"*`, true
}
