package components

import (
	"bytes"
	"testing"

	"github.com/egoist/mygo/ui"
)

func sentenceImage(t *testing.T, runs ...Run) (*ui.Tester, []byte) {
	t.Helper()
	tt := newTester(t, func() { Sentence(runs...) }, 400, 60)
	tt.Frame()
	return tt, tt.Image().Pix
}

func TestAStrongRunIsDrawnHeavierAndTheSentenceIsReadAsOne(t *testing.T) {
	tt, strong := sentenceImage(t, Plain("Allow "), Strong("mail.example.test"), Plain(" to connect?"))
	_, plain := sentenceImage(t, Plain("Allow "), Plain("mail.example.test"), Plain(" to connect?"))
	if bytes.Equal(strong, plain) {
		t.Error("the strong run is drawn like the plain one")
	}
	if _, ok := tt.AccessNamed("Allow mail.example.test to connect?"); !ok {
		t.Errorf("no single sentence for assistive technology: %+v", tt.AccessAll())
	}
}
