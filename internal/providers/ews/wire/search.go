package wire

import "strings"

// AQSPhrase turns user text into one Advanced Query Syntax phrase: the text
// in double quotes, followed by *.
//
// AQS documents no escape for a double quote inside a phrase, so quotes and
// backslashes in the text become spaces rather than being trusted to a rule
// the documentation does not give, and the phrase can never end early. The
// documentation defines * only after the closing quote, so a * in the text is
// a space too and the one * the result ends with is the one added here. Inside
// the quotes from:, OR, parentheses and .. are phrase text, not operators. The
// trailing * is the documented ordered prefix match, so a typed word prefix
// finds its words. The caller sends the result as element text, which
// encoding/xml escapes. The result is false when no text is left.
// https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/how-to-perform-an-aqs-search-by-using-ews-in-exchange
func AQSPhrase(text string) (string, bool) {
	words := strings.Fields(strings.NewReplacer(`"`, " ", `\`, " ", `*`, " ").Replace(text))
	if len(words) == 0 {
		return "", false
	}
	return `"` + strings.Join(words, " ") + `"*`, true
}
