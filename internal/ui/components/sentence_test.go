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

func TestALongHostWrapsInsideItsBoxAndTheShownTextIsExactlyTheHost(t *testing.T) {
	const host = "https://averylonglabelaveryverylonglabelaveryverylonglabel.example.test"
	tt := newTester(t, func() {
		Sentence(Plain("Allow "), Strong(host), Plain(" to connect?"))
	}, 330, 160)
	tt.Frame()
	if !tt.HasExactText(host) {
		t.Errorf("the host is not shown exactly as it is, texts %q", tt.Texts())
	}
	at, ok := tt.Find(host)
	if !ok {
		t.Fatalf("no host; texts %q", tt.Texts())
	}
	if at.X < 0 || at.X+at.W > 330 {
		t.Errorf("the host leaves the window: %+v", at)
	}
	if at.H < 2*14 {
		t.Errorf("the host is %.1f px tall, want it wrapped on two lines or more", at.H)
	}
}
