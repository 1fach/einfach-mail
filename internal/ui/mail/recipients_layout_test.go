package mail

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	domainmail "einfach-mail/internal/domain/mail"
)

// captureDir, when set, is where the layout tests save what they draw.
const captureDir = "EM_RECIPIENTS_CAPTURE_DIR"

func saveCapture(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv(captureDir)
	if dir == "" {
		return
	}
	file, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

// awkwardPeople are names a hostile or foreign message can hold: a long one, a
// right-to-left one beside left-to-right ones, one of many combining marks, and
// one that a cut would split in the middle of a cluster.
func awkwardPeople() []domainmail.RecipientEntry {
	return []domainmail.RecipientEntry{
		person("Ada Lin", "ada.lin@example.test"),
		person("שרה כהן", "sara.cohen@example.test"),
		person("محمد علي", "mohamed.ali@example.test"),
		person("Zalgo Z̷̧̛͓̞̖̦̼͉̲̘̬̙͈̗̻̲̹̈̊̓̇̐͒͋͆̓͠a̶͙̓l̸̢͕̽g̴̹͍̽͂̊̚o̷̰̍", "zalgo@example.test"),
		person(strings.Repeat("Extraordinarily Long Name ", 12), "long.name@example.test"),
		person(strings.Repeat("👩🏽‍🚀", 60), "emoji@example.test"),
		person("Bo Roe", "bo.roe@example.test"),
	}
}

var layoutCases = []struct {
	name          string
	width, height float32
	scale         float32
}{
	{"wide", 1440, 900, 1},
	{"narrow", 700, 900, 1},
	{"wide-125", 1440, 900, 1.25},
	{"narrow-125", 700, 900, 1.25},
	{"wide-150", 1440, 900, 1.5},
	{"narrow-150", 700, 900, 1.5},
}

func TestLinesStayInTheReaderAtEveryWidthAndTextSize(t *testing.T) {
	for _, tc := range layoutCases {
		t.Run(tc.name, func(t *testing.T) {
			e := openRecipientsWith(t, allMailCapabilities(), recipientsOf(awkwardPeople(), people(2), nil), tc.width, tc.height,
				ui.TesterOptions{Preferences: ui.Preferences{TextScale: tc.scale}})
			for range 3 {
				e.tt.Frame()
			}
			saveCapture(t, e.tt, "reader-awkward-"+tc.name)
			to, ok := e.line("To")
			if !ok {
				t.Fatal("no To line")
			}
			cc, _ := e.line("Cc")
			if to.Bounds.X+to.Bounds.W > tc.width+0.5 {
				t.Errorf("the To line ends at %v in a window %v wide", to.Bounds.X+to.Bounds.W, tc.width)
			}
			if cc.Bounds.Y < to.Bounds.Y+to.Bounds.H-0.5 {
				t.Errorf("Cc at y %v starts inside To, which ends at %v", cc.Bounds.Y, to.Bounds.Y+to.Bounds.H)
			}
			names := e.tt.AccessAll()
			for _, info := range names {
				if info.Role != ui.RoleListItem || !strings.Contains(info.Name, "@example.test") || strings.Contains(info.Name, "<") || info.Bounds.W == 0 {
					continue
				}
				if info.Bounds.X < to.Bounds.X-4 || info.Bounds.X+info.Bounds.W > to.Bounds.X+to.Bounds.W+4 {
					t.Errorf("%q at %v leaves the line %v", info.Name, info.Bounds, to.Bounds)
				}
				if info.Bounds.W > 240*tc.scale+8 {
					t.Errorf("%q is %v wide, over the cut at %v", info.Name, info.Bounds.W, 240*tc.scale)
				}
			}
		})
	}
}

func TestRightToLeftNamesKeepTheirOrderAndTheirNeighbours(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf(awkwardPeople()[:3], nil, nil), 1440, 900)
	var xs []float32
	for _, name := range []string{"Ada Lin, ada.lin@example.test", "שרה כהן, sara.cohen@example.test", "محمد علي, mohamed.ali@example.test"} {
		xs = append(xs, e.person(t, name).Bounds.X)
	}
	if !(xs[0] < xs[1] && xs[1] < xs[2]) {
		t.Errorf("names run in the order %v, want the order of the message", xs)
	}
	ada := e.person(t, "Ada Lin, ada.lin@example.test")
	// A left-to-right neighbour must not move when its neighbour reads right to
	// left: it starts where a plain name of its own would.
	plain := openRecipients(t, allMailCapabilities(), recipientsOf([]domainmail.RecipientEntry{
		person("Ada Lin", "ada.lin@example.test"), person("Sara Cohen", "sara.cohen@example.test"),
	}, nil, nil), 1440, 900)
	if got, want := ada.Bounds.X, plain.person(t, "Ada Lin, ada.lin@example.test").Bounds.X; got != want {
		t.Errorf("a name before a right-to-left one starts at %v, not %v", got, want)
	}
}

// blank reports whether every pixel of img inside r is the one at its corner.
func blank(img *image.RGBA, r ui.Rect, scale float32) bool {
	x0, x1 := int(r.X*scale), int((r.X+r.W)*scale)
	y0, y1 := int(r.Y*scale), int((r.Y+r.H)*scale)
	if y1 <= y0 || x1 <= x0 {
		return true
	}
	first := img.RGBAAt(x0, y0)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if img.RGBAAt(x, y) != first {
				return false
			}
		}
	}
	return true
}

func TestManyCombiningMarksDrawNothingOutsideTheirLine(t *testing.T) {
	marks := strings.Repeat("Z̷̧̛͓̞̖̦̼͉̲̘̬̙͈̗̻̲̹̈̊̓̇̐͒͋͆̓͠a̶͙̓l̸̢͕̽g̴̹͍̽͂̊̚o̷̰̍", 10)
	e := openRecipients(t, allMailCapabilities(), recipientsOf(
		[]domainmail.RecipientEntry{person(marks, "zalgo@example.test")},
		[]domainmail.RecipientEntry{person("Ed", "ed@example.test")}, nil), 1440, 900)
	e.tt.Frame()
	img := e.tt.Image()
	scale := float32(img.Bounds().Dx()) / 1440
	saveCapture(t, e.tt, "reader-combining-marks")
	var sender, address ui.AccessInfo
	for _, info := range e.tt.AccessAll() {
		if info.Role == ui.RoleText && info.Bounds.X > 640 {
			switch info.Name {
			case "Ada Lin":
				sender = info
			case "ada@example.test":
				address = info
			}
		}
	}
	if sender.Bounds.W == 0 || address.Bounds.W == 0 {
		t.Fatal("no sender in the reader")
	}
	var name ui.AccessInfo
	for _, info := range e.tt.AccessAll() {
		if info.Role == ui.RoleListItem && strings.HasSuffix(info.Name, ", zalgo@example.test") {
			name = info
		}
	}
	cc := e.person(t, "Ed, ed@example.test")
	// The rows between the name's box and its neighbours' text hold nothing. The
	// name's own ring room, inside the scroll area's clip, is left out: a mark
	// may reach into it. The sender's address is left out of the rows above,
	// where its own glyphs reach down, and the Cc name out of the rows below.
	textBottom := name.Bounds.Y + name.Bounds.H - recipientRingY
	fromX := address.Bounds.X + address.Bounds.W
	above := ui.Rect{X: fromX, Y: sender.Bounds.Y + sender.Bounds.H, W: name.Bounds.X + name.Bounds.W - fromX, H: name.Bounds.Y - sender.Bounds.Y - sender.Bounds.H}
	// Past the short Cc name, the rows under the line are empty down to the Cc line's own bottom.
	ccEnd := cc.Bounds.X + cc.Bounds.W + 8
	below := ui.Rect{X: ccEnd, Y: textBottom + 1.5, W: name.Bounds.X + name.Bounds.W - ccEnd, H: cc.Bounds.Y + cc.Bounds.H - textBottom - 1.5}
	if above.W < 20 || below.H < 1 || below.W < 20 {
		t.Fatalf("the rows to check are too small: above %v, below %v", above, below)
	}
	if !blank(img, above, scale) {
		t.Errorf("combining marks draw between the sender and the line, in %v", above)
	}
	if !blank(img, below, scale) {
		t.Errorf("combining marks draw between the line and the Cc line, in %v", below)
	}
}

func TestOpeningAMessageAndItsListIsInstant(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf(people(15), nil, nil), 1440, 900)
	before, _ := e.line("To")
	e.tt.Advance(time.Second)
	after, _ := e.line("To")
	if before.Bounds != after.Bounds {
		t.Errorf("the To line moved from %v to %v after the message opened", before.Bounds, after.Bounds)
	}
	if err := e.tt.Click("and 12 more"); err != nil {
		t.Fatal(err)
	}
	opened, _ := e.line("To")
	e.tt.Advance(time.Second)
	settled, _ := e.line("To")
	if opened.Bounds != settled.Bounds {
		t.Errorf("the opened list is %v at first and %v later, so it moves", opened.Bounds, settled.Bounds)
	}
}

func TestOpenedListIsAboutSixLinesHighAndTheBodyStaysInView(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf(people(300), people(1), nil), 1440, 900)
	if err := e.tt.Click("and 297 more"); err != nil {
		t.Fatal(err)
	}
	for range 30 {
		e.tt.Frame()
	}
	to, _ := e.line("To")
	if to.Bounds.H > 130 {
		t.Errorf("the opened To line is %v high, want about six lines", to.Bounds.H)
	}
	if info, ok := e.tt.AccessByRole(ui.RoleText, "Body for x1"); !ok || info.Bounds.Y+info.Bounds.H > 900 {
		t.Errorf("the message body is out of view: %v", info.Bounds)
	}
}

func TestTheLastClosedNameTakesNoCommaBeforeTheCount(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf(people(5), nil, nil), 1440, 900)
	bounds := func(n int) ui.Rect {
		return e.person(t, fmt.Sprintf("Person %02d, person%02d@example.test", n, n)).UnclippedBounds
	}
	first, second, third := bounds(1), bounds(2), bounds(3)
	more, ok := e.button("and 2 more")
	if !ok {
		t.Fatal("no count")
	}
	afterComma := second.X - (first.X + first.W)
	beforeCount := more.UnclippedBounds.X - (third.X + third.W)
	if beforeCount > afterComma {
		t.Errorf("the count stands %.1f px from the third name and the second name %.1f px from the first, so a comma is drawn before the count", beforeCount, afterComma)
	}
}

func TestTheAvatarAndTheTimeStayAtTheTopOfTheLines(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf(people(2), people(1), nil), 1440, 900)
	to, ok := e.line("To")
	if !ok {
		t.Fatal("no To line")
	}
	avatar, ok := e.tt.AccessByRole(ui.RoleImage, "Ada Lin")
	if !ok {
		t.Fatal("no avatar")
	}
	var stamp ui.AccessInfo
	for _, info := range e.tt.AccessAll() {
		if info.Role == ui.RoleText && strings.HasPrefix(info.Name, "Today, ") {
			stamp = info
		}
	}
	if stamp.Name == "" {
		t.Fatal("no received time")
	}
	// The sender name also heads a row of the message list, left of the reader.
	var sender ui.AccessInfo
	for _, info := range e.tt.AccessAll() {
		if info.Role == ui.RoleText && info.Name == "Ada Lin" && info.Bounds.X > avatar.Bounds.X {
			sender = info
		}
	}
	if sender.Name == "" {
		t.Fatal("no sender name")
	}
	if avatar.Bounds.Y > sender.Bounds.Y+1 || stamp.Bounds.Y > sender.Bounds.Y+1 || sender.Bounds.Y >= to.Bounds.Y {
		t.Errorf("the avatar starts at %.0f and the time at %.0f, not at the sender name at %.0f above the To line at %.0f",
			avatar.Bounds.Y, stamp.Bounds.Y, sender.Bounds.Y, to.Bounds.Y)
	}
}
