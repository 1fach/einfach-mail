package mail

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

type viewerFile struct {
	name, contentType string
	data              []byte
}

// viewerHarness opens a message whose attachments are files, each named
// att-<index>.
func viewerHarness(t *testing.T, files ...viewerFile) (*mailTestHarness, *ui.Tester, *fakeUIAttachmentFiles) {
	t.Helper()
	return viewerHarnessWith(t, nil, files...)
}

// viewerHarnessWith sets the view's options with configure before it mounts.
func viewerHarnessWith(t *testing.T, configure func(*Options), files ...viewerFile) (*mailTestHarness, *ui.Tester, *fakeUIAttachmentFiles) {
	t.Helper()
	h := newMailTestHarness(t, domainaccount.ReadOnlyMailCapabilities())
	if configure != nil {
		configure(&h.view.opts)
	}
	saver := newFakeUIAttachmentFiles()
	saver.saveChosen = true
	h.view.opts.AttachmentFiles = saver

	msg := makeMessageWithHasAttachments(h.inboxRef, "msg-att", "With Files", domainshared.Some(true), h.now)
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "body")))
	atts := make([]domainmail.Attachment, len(files))
	h.provider.AttachmentBytesByID = map[string][]byte{}
	for i, f := range files {
		id := applicationtest.Must(domainmail.NewAttachmentID("att-" + string(rune('0'+i))))
		atts[i] = applicationtest.Must(domainmail.NewAttachment(id, f.name, f.contentType, domainshared.Some(int64(len(f.data))), domainmail.AttachmentKindFile, false))
		h.provider.AttachmentBytesByID[id.Value()] = f.data
	}
	h.provider.AttachmentsByMessage = map[domainshared.MessageID][]domainmail.Attachment{msg.ID(): atts}

	h.view.commit(func() { h.view.folders = h.provider.Folders })
	h.view.commit(func() { h.view.setSelectedFolder(&h.inboxRef) })
	h.view.commit(func() { h.view.messages = []domainmail.Message{msg} })
	h.view.commit(func() { h.view.syncStatus = syncUpToDate })

	tt := newTester(t, h.renderShell, 1440, 960)
	t.Cleanup(h.view.Close)
	tt.Frame()
	h.view.commit(func() { h.view.openMessage(msg.ID()) })
	waitMailUntil(t, tt, func() bool {
		return h.view.mainReader.detail.attachState == attachLoaded && len(h.view.mainReader.detail.attachments) == len(files)
	}, "attachments listed")
	tt.Frame()
	return h, tt, saver
}

func openViewerOn(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if err := tt.Click("Preview " + name); err != nil {
		t.Fatalf("click the %s row: %v", name, err)
	}
	tt.Frame()
}

func waitViewerPhase(t *testing.T, h *mailTestHarness, tt *ui.Tester, phase viewerPhase) {
	t.Helper()
	waitMailUntil(t, tt, func() bool { return h.view.mainReader.viewer.phase == phase }, "viewer phase")
	tt.Frame()
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestViewerOpensFromTheRowAndClosesByEscapeScrimAndCloseButton(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := viewerHarness(t, viewerFile{"notes.txt", "text/plain", []byte("hello from the notes")})

	closers := map[string]func(){
		"Escape":       func() { tt.Key(0, ui.KeyEscape) },
		"close button": func() { _ = tt.Click("Close preview") },
		"scrim":        func() { tt.ClickAt(ui.Point{X: 4, Y: 950}) },
	}
	for name, closeIt := range closers {
		openViewerOn(t, tt, "notes.txt")
		waitViewerPhase(t, h, tt, viewerReady)
		if sp := h.view.mainReader.viewer.preview; sp == nil || sp.source.Buffer.String() != "hello from the notes" {
			t.Fatal("the text did not load into the editor")
		}
		if _, ok := tt.AccessNamed("Attachment source"); !ok {
			t.Fatalf("the read-only editor is not shown; texts=%q", tt.Texts())
		}
		closeIt()
		tt.Frame()
		if vw := h.view.mainReader.viewer; vw.open() || vw.preview != nil {
			t.Fatalf("%s left the viewer open (phase %v)", name, vw.phase)
		}
		if _, ok := tt.AccessNamed("Attachment source"); ok {
			t.Fatalf("%s left the preview on screen", name)
		}
	}
	if got := countCalls(h, "DownloadMessageAttachment"); got != len(closers) {
		t.Fatalf("downloads = %d, want one per opening", got)
	}
}

func TestViewerPagerStepsOntoAnUnsupportedFileWithoutFetchingIt(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := viewerHarness(t,
		viewerFile{"budget.csv", "text/csv", []byte("Team,Owner\nPlatform,Ada\nPayments,Marcus\n")},
		viewerFile{"Q4-plan.pdf", "application/pdf", []byte("%PDF-1.7\n")},
	)
	openViewerOn(t, tt, "budget.csv")
	waitViewerPhase(t, h, tt, viewerReady)
	if !tt.HasText("1 / 2") || !tt.HasText("Platform") || !tt.HasText("CSV · 40 B · 2 rows · 2 cols") {
		t.Fatalf("the table did not show; texts=%q", tt.Texts())
	}

	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if phase := h.view.mainReader.viewer.phase; phase != viewerUnsupported {
		t.Fatalf("phase after stepping = %v, want unsupported", phase)
	}
	if !tt.HasText("2 / 2") || !tt.HasText("PDF files aren't previewed in the app.") {
		t.Fatalf("the PDF card did not show; texts=%q", tt.Texts())
	}
	if h.view.mainReader.viewer.preview != nil || tt.HasText("Platform") {
		t.Fatal("the table's preview outlived the step")
	}
	if got := countCalls(h, "DownloadMessageAttachment"); got != 1 {
		t.Fatalf("downloads = %d, want only the CSV's", got)
	}

	// Past the last attachment the pager stays put.
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if h.view.mainReader.viewer.index != 1 {
		t.Fatalf("index = %d, want 1", h.view.mainReader.viewer.index)
	}
	tt.Key(0, ui.KeyLeft)
	waitViewerPhase(t, h, tt, viewerReady)
	if h.view.mainReader.viewer.index != 0 {
		t.Fatalf("index after the left arrow = %d, want 0", h.view.mainReader.viewer.index)
	}

	if err := tt.Click("Next attachment"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Previous attachment"); err != nil {
		t.Fatal(err)
	}
	waitViewerPhase(t, h, tt, viewerReady)
	if !tt.HasText("1 / 2") {
		t.Fatalf("Previous did not step back; texts=%q", tt.Texts())
	}
}

func TestViewerHidesThePagerForOneAttachment(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := viewerHarness(t, viewerFile{"notes.txt", "text/plain", []byte("one")})
	openViewerOn(t, tt, "notes.txt")
	waitViewerPhase(t, h, tt, viewerReady)
	if tt.HasText("1 / 1") {
		t.Fatal("a single attachment shows a pager")
	}
	if _, ok := tt.AccessNamed("Next attachment"); ok {
		t.Fatal("a single attachment offers Next")
	}
}

func TestViewerMismatchShowsTheWarningCardAndSavingNeverOffersOpen(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, saver := viewerHarness(t, viewerFile{"notes.txt", "text/plain", []byte{'o', 'k', 0xff, 0xfe}})
	openViewerOn(t, tt, "notes.txt")
	waitViewerPhase(t, h, tt, viewerMismatch)
	if !tt.HasText("This file's contents don't match its type and can't be previewed.") {
		t.Fatalf("the mismatch card did not show; texts=%q", tt.Texts())
	}
	if h.view.mainReader.viewer.preview != nil {
		t.Fatal("a mismatched file kept a preview")
	}

	saver.setSavePath("/tmp/notes.txt")
	if err := tt.Click("Save as…"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool {
		_, ok := h.view.mainReader.detail.savedAttachments["att-0"]
		return ok && !h.view.mainReader.detail.attachSaveActive
	}, "the save")
	if got := h.view.mainReader.detail.savedAttachments["att-0"].policy; got != domainmail.OpenPolicyBlocked {
		t.Fatalf("policy of a mismatched file = %v, want blocked", got)
	}
}

func TestViewerCancelWhileLoadingDropsTheLateResult(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := viewerHarness(t, viewerFile{"notes.txt", "text/plain", []byte("late text")})
	gate := make(chan struct{})
	h.provider.DownloadAttachmentFn = func(domainmail.FolderReference, domainshared.MessageID, domainmail.AttachmentID) ([]byte, error) {
		<-gate
		return []byte("late text"), nil
	}

	openViewerOn(t, tt, "notes.txt")
	if !tt.HasText("Loading attachment…") {
		t.Fatalf("no loading state; texts=%q", tt.Texts())
	}
	if !h.view.CanNavigateAway() {
		t.Fatal("a loading preview blocks navigation")
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if h.view.mainReader.viewer.open() || h.view.mainReader.viewer.cancel != nil {
		t.Fatal("Cancel left the viewer or its fetch running")
	}

	close(gate)
	for range 20 {
		tt.Frame()
	}
	if vw := h.view.mainReader.viewer; vw.open() || vw.preview != nil {
		t.Fatal("the canceled fetch's result reached the viewer")
	}
}

func TestViewerClosesWhenTheMessageChanges(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := viewerHarness(t, viewerFile{"notes.txt", "text/plain", []byte("first message notes")})
	openViewerOn(t, tt, "notes.txt")
	waitViewerPhase(t, h, tt, viewerReady)

	h.view.commit(func() { h.view.mainReader.reset(messageDetailState{kind: detailEmpty}) })
	tt.Frame()
	if vw := h.view.mainReader.viewer; vw.open() || vw.preview != nil {
		t.Fatal("the viewer outlived its message")
	}
	if _, ok := tt.AccessNamed("Attachment preview"); ok {
		t.Fatal("the viewer is still drawn")
	}
}

func TestAttachmentMenuOffersPreviewOnlyForPreviewableFiles(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt, _ := viewerHarness(t,
		viewerFile{"chart.png", "image/png", []byte("png")},
		viewerFile{"Q4-plan.pdf", "application/pdf", []byte("%PDF-1.7\n")},
	)
	menuOf := func(name string) string {
		t.Helper()
		rect, ok := attachmentRect(tt, name)
		if !ok {
			t.Fatalf("no %s row; texts=%q", name, tt.Texts())
		}
		tt.RightClickAt(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
		menu := shownMenu(tt)
		closeMenu(tt)
		return strings.Join(menu, "|")
	}
	if got := menuOf("chart.png"); got != "Preview|-|Save as…" {
		t.Fatalf("menu of a PNG = %q, want Preview first", got)
	}
	if got := menuOf("Q4-plan.pdf"); got != "Save as…" {
		t.Fatalf("menu of a PDF = %q, want no Preview", got)
	}
}

func TestViewerPreviewMenuItemOpensTheViewer(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := viewerHarness(t, viewerFile{"README.md", "text/markdown", []byte("# Release notes\n\nSee [the guide](https://example.test/guide).\n")})
	rect, _ := attachmentRect(tt, "README.md")
	tt.RightClickAt(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
	if err := chooseMenuItem(tt, "Preview"); err != nil {
		t.Fatal(err)
	}
	waitViewerPhase(t, h, tt, viewerReady)
	if !tt.HasText("Release notes") {
		t.Fatalf("the Markdown did not render; texts=%q", tt.Texts())
	}
	if err := tt.Click("Source"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if sp := h.view.mainReader.viewer.preview; sp == nil || !sp.showSource {
		t.Fatal("Source did not switch to the source")
	}
}

// An attachment's Markdown is untrusted: only a link the app's policy allows
// opens, an image never loads, and HTML shows as its source.
func TestViewerMarkdownDrawsAnUntrustedDocumentInertly(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	doc := "# Release notes\n\n" +
		"[script link](javascript:alert(1))\n\n[local file](file:///etc/passwd)\n\n" +
		"[plain web](http://example.test/plain)\n\n[back to top](#release-notes)\n\n" +
		"[safe guide](https://example.test/guide)\n\n" +
		"![local picture](file:///etc/hosts)\n\n" +
		"<script>alert(2)</script>\n"
	h, tt, _ := viewerHarness(t, viewerFile{"README.md", "text/markdown", []byte(doc)})
	openViewerOn(t, tt, "README.md")
	waitViewerPhase(t, h, tt, viewerReady)

	for _, link := range []string{"script link", "local file", "plain web", "back to top", "safe guide"} {
		r, ok := tt.Find(link)
		if !ok {
			t.Fatalf("no %q link; texts=%q", link, tt.Texts())
		}
		// The paragraph's box spans the column. Its text starts at the left.
		tt.ClickAt(ui.Point{X: r.X + 8, Y: r.Y + r.H/2})
		tt.Frame()
	}
	if got := tt.OpenedURLs(); len(got) != 1 || got[0] != "https://example.test/guide" {
		t.Fatalf("opened %q, want only https://example.test/guide", got)
	}
	if !tt.HasText("<script>alert(2)</script>") {
		t.Fatalf("the HTML block is not shown as its source; texts=%q", tt.Texts())
	}
	if opts := attachmentMarkdownOptions(nil); opts.LoadImage != nil || opts.HTML != nil {
		t.Fatal("an attachment's Markdown has an image loader or an HTML builder")
	}
}

func TestViewerDecodesAnImageAndRefusesOneTooLargeToDecode(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := viewerHarness(t,
		viewerFile{"chart.png", "image/png", pngBytes(t, 40, 20)},
		viewerFile{"huge.png", "image/png", pngBytes(t, domainmail.MaxPreviewImageSide+1, 1)},
	)
	openViewerOn(t, tt, "chart.png")
	waitViewerPhase(t, h, tt, viewerReady)
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "40×20") {
		t.Fatalf("the image's size is not shown; texts=%q", tt.Texts())
	}
	if err := tt.Click("Rotate 90°"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Actual size"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if sp := h.view.mainReader.viewer.preview; sp.quarterTurns != 1 || sp.zoom != 1 || !tt.HasText("100%") {
		t.Fatalf("rotate and actual size gave turns=%d zoom=%v", sp.quarterTurns, sp.zoom)
	}

	tt.Key(0, ui.KeyRight)
	waitMailUntil(t, tt, func() bool { return h.view.mainReader.viewer.phase == viewerFailed }, "the oversized image")
	tt.Frame()
	if !tt.HasText("This file is too large to preview.") {
		t.Fatalf("texts=%q", tt.Texts())
	}
}

func TestViewerMarksImageBytesThatDoNotDecodeAsAMismatch(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	// PNG's magic bytes pass the content check, and the rest is not a PNG.
	broken := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("not really")...)
	h, tt, _ := viewerHarness(t, viewerFile{"chart.png", "image/png", broken})
	openViewerOn(t, tt, "chart.png")
	waitViewerPhase(t, h, tt, viewerMismatch)
}

func TestParsePreviewTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		text     string
		sep      rune
		wantRows int
		wantCols int
		wantNil  bool
	}{
		{name: "csv", text: "a,b\n1,2\n3,4\n", sep: ',', wantRows: 2, wantCols: 2},
		{name: "tsv", text: "a\tb\tc\n1\t2\t3\n", sep: '\t', wantRows: 1, wantCols: 3},
		{name: "ragged rows pad to the widest", text: "a\n1,2,3\n", sep: ',', wantRows: 1, wantCols: 3},
		{name: "bad quoting", text: "a,\"b\n1,2\n", sep: ',', wantNil: true},
		{name: "empty", text: "", sep: ',', wantNil: true},
		{name: "too many columns", text: strings.Repeat("x,", maxPreviewTableColumns) + "x\n", sep: ',', wantNil: true},
		{name: "rows at the limit", text: "h\n" + strings.Repeat("r\n", maxPreviewTableRows), sep: ',', wantRows: maxPreviewTableRows, wantCols: 1},
		{name: "too many rows", text: "h\n" + strings.Repeat("r\n", maxPreviewTableRows+1), sep: ',', wantNil: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			table := parsePreviewTable(tt.text, tt.sep)
			if tt.wantNil {
				if table != nil {
					t.Fatalf("table = %d rows, want none", len(table.rows))
				}
				return
			}
			if table == nil || len(table.rows) != tt.wantRows || len(table.header) != tt.wantCols {
				t.Fatalf("table = %+v, want %d rows of %d", table, tt.wantRows, tt.wantCols)
			}
			for _, row := range table.rows {
				if len(row.cells) != tt.wantCols {
					t.Fatalf("row %d has %d cells, want %d", row.index, len(row.cells), tt.wantCols)
				}
			}
		})
	}
}

func TestFitScaleShrinksButNeverEnlarges(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		stageW, stageH float32
		w, h, turns    int
		want           float32
	}{
		{"small image keeps its size", 1000, 800, 200, 100, 0, 1},
		{"wide image fits the width", 800, 800, 1600, 400, 0, 0.5},
		{"a quarter turn swaps the sides", 800, 400, 400, 1600, 1, 0.5},
		{"no room yet", 0, 0, 100, 100, 0, 1},
	}
	for _, tt := range tests {
		if got := fitScale(tt.stageW, tt.stageH, tt.w, tt.h, tt.turns); got != tt.want {
			t.Errorf("%s: fitScale = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// Signing out or quitting closes the viewer, and the window it popped out to.
func TestViewerClosesWithTheView(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := viewerHarness(t, viewerFile{"notes.txt", "text/plain", []byte("closing notes")})
	host := &fakePopoutHost{t: t}
	h.view.opts.PopoutHost = host
	openViewerOn(t, tt, "notes.txt")
	waitViewerPhase(t, h, tt, viewerReady)
	if err := tt.Click(popOutLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	win := host.only()

	h.view.Close()
	if vw := h.view.mainReader.viewer; vw.open() || vw.preview != nil || !win.closed {
		t.Fatal("closing the view left the viewer or its window open")
	}
}

func TestViewerClosesWithItsPoppedOutReader(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := viewerHarness(t, viewerFile{"notes.txt", "text/plain", []byte("popped reader notes")})
	host := &fakePopoutHost{t: t}
	h.view.opts.PopoutHost = host
	h.view.commit(h.view.popOutReader)
	tt.Frame()
	reader := host.only()
	rt := reader.tester()
	rt.Frame()
	pane := h.view.popped
	openViewerOn(t, rt, "notes.txt")
	waitMailUntil(t, tt, func() bool { return pane.viewer.phase == viewerReady }, "the popped reader's viewer")

	reader.userClose()
	tt.Frame()
	if pane.viewer.open() || pane.viewer.preview != nil {
		t.Fatal("closing the reader window left its viewer open")
	}
}

func TestViewerPopsOutWithoutFetchingAgainAndDocksBack(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := viewerHarness(t, viewerFile{"notes.txt", "text/plain", []byte("popped notes")})
	host := &fakePopoutHost{t: t}
	h.view.opts.PopoutHost = host
	openViewerOn(t, tt, "notes.txt")
	waitViewerPhase(t, h, tt, viewerReady)

	if err := tt.Click(popOutLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	win := host.only()
	if win.opts.StateKey != "attachment-viewer" {
		t.Errorf("viewer window StateKey = %q, want %q", win.opts.StateKey, "attachment-viewer")
	}
	wt := win.tester()
	wt.Frame()
	if _, ok := tt.AccessNamed("Attachment preview"); ok {
		t.Fatal("the overlay stayed in the main window")
	}
	if _, ok := wt.AccessNamed("Attachment source"); !ok || !wt.HasText("notes.txt") {
		t.Fatalf("the window does not show the preview; texts=%q", wt.Texts())
	}
	if _, ok := wt.AccessNamed("Close preview"); ok {
		t.Fatal("the window has a × of its own")
	}

	if err := wt.Click(dockBackLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !win.closed || !h.view.mainReader.viewer.open() {
		t.Fatal("Dock back did not bring the viewer back to the main window")
	}
	if _, ok := tt.AccessNamed("Attachment source"); !ok {
		t.Fatal("the docked viewer does not show the preview")
	}
	if got := countCalls(h, "DownloadMessageAttachment"); got != 1 {
		t.Fatalf("downloads = %d, want 1: moving the preview fetches nothing", got)
	}

	if err := tt.Click(popOutLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	host.only().userClose()
	tt.Frame()
	if vw := h.view.mainReader.viewer; vw.open() || vw.preview != nil {
		t.Fatal("closing the pop-out window left the viewer open")
	}
}

func TestViewerFindKeyOpensTheSourceFind(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := viewerHarness(t, viewerFile{"notes.txt", "text/plain", []byte("find these notes")})
	openViewerOn(t, tt, "notes.txt")
	waitViewerPhase(t, h, tt, viewerReady)
	if _, ok := tt.AccessNamed("Match case"); ok {
		t.Fatal("the find bar shows before Cmd+F")
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if _, ok := tt.AccessNamed("Match case"); !ok {
		t.Fatal("Cmd+F did not open the source's find bar")
	}
}

// The popped-out viewer's window holds only the viewer, so its keys page and
// find wherever the focus is.
func TestViewerWindowPagesAndFindsByKey(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := viewerHarness(t,
		viewerFile{"notes.txt", "text/plain", []byte("windowed notes")},
		viewerFile{"Q4-plan.pdf", "application/pdf", []byte("%PDF-1.7\n")},
	)
	host := &fakePopoutHost{t: t}
	h.view.opts.PopoutHost = host
	openViewerOn(t, tt, "notes.txt")
	waitViewerPhase(t, h, tt, viewerReady)
	if err := tt.Click(popOutLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	wt := host.only().tester()
	wt.Frame()

	wt.Key(0, ui.KeyRight)
	wt.Frame()
	if h.view.mainReader.viewer.index != 1 {
		t.Fatalf("index after the right arrow = %d, want 1", h.view.mainReader.viewer.index)
	}
	wt.Key(0, ui.KeyLeft)
	waitViewerPhase(t, h, tt, viewerReady)
	wt.Frame()
	if h.view.mainReader.viewer.index != 0 {
		t.Fatalf("index after the left arrow = %d, want 0", h.view.mainReader.viewer.index)
	}
	wt.Key(ui.Cmd, ui.KeyF)
	wt.Frame()
	if _, ok := wt.AccessNamed("Match case"); !ok {
		t.Fatal("Cmd+F did not open the find bar in the viewer's window")
	}
}

// The reading pane and a popped-out reader each have their own viewer: each
// window shows only its own, and closing one's window leaves the other open.
func TestViewerOfAPoppedOutReaderIsItsOwn(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := viewerHarness(t, viewerFile{"notes.txt", "text/plain", []byte("two pane notes")})
	host := &fakePopoutHost{t: t}
	h.view.opts.PopoutHost = host
	openViewerOn(t, tt, "notes.txt")
	waitViewerPhase(t, h, tt, viewerReady)

	h.view.commit(h.view.popOutReader)
	tt.Frame()
	reader := host.only()
	rt := reader.tester()
	rt.Frame()
	if _, ok := rt.AccessNamed("Attachment preview"); ok {
		t.Fatal("the reader window shows the reading pane's viewer")
	}

	pane := h.view.popped
	openViewerOn(t, rt, "notes.txt")
	waitMailUntil(t, tt, func() bool { return pane.viewer.phase == viewerReady }, "the popped reader's viewer")
	rt.Frame()
	if _, ok := rt.AccessNamed("Attachment preview"); !ok {
		t.Fatal("the reader window does not show its own viewer")
	}

	h.view.commit(func() { h.view.popOutViewer(pane) })
	tt.Frame()
	viewerWindow := host.windows[len(host.windows)-1]
	if viewerWindow == reader || viewerWindow.closed {
		t.Fatal("the popped reader's viewer did not get a window")
	}
	viewerWindow.userClose()
	tt.Frame()
	if pane.viewer.open() || pane.viewer.preview != nil {
		t.Fatal("closing its window left the popped reader's viewer open")
	}
	if !h.view.mainReader.viewer.open() {
		t.Fatal("closing the popped reader's viewer window closed the reading pane's viewer")
	}
}

func TestViewerMarkdownScrollsToAHeadingInTheDocument(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	var doc strings.Builder
	doc.WriteString("[jump to the end](#the-end)\n\n")
	for i := range 80 {
		doc.WriteString("Filler paragraph " + strconv.Itoa(i) + ".\n\n")
	}
	doc.WriteString("## The end\n\nLast line.\n")
	h, tt, _ := viewerHarness(t, viewerFile{"long.md", "text/markdown", []byte(doc.String())})
	openViewerOn(t, tt, "long.md")
	waitViewerPhase(t, h, tt, viewerReady)

	dialog, ok := tt.AccessNamed("Attachment preview")
	if !ok {
		t.Fatal("no viewer")
	}
	inView := func() bool {
		r, ok := tt.Find("The end")
		return ok && r.Y >= dialog.Bounds.Y && r.Y+r.H <= dialog.Bounds.Y+dialog.Bounds.H
	}
	if inView() {
		t.Fatal("the heading shows before the link is clicked")
	}
	r, ok := tt.Find("jump to the end")
	if !ok {
		t.Fatalf("no link; texts=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: r.X + 8, Y: r.Y + r.H/2})
	tt.Advance(time.Second)
	if !inView() {
		t.Fatal("the link did not scroll to its heading")
	}
	if got := tt.OpenedURLs(); len(got) != 0 {
		t.Fatalf("an in-document link opened %q", got)
	}
}

func TestAttachmentTypeLabelReadsTheSanitizedName(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"report.pdf":  "PDF",
		"report.pdf.": "PDF",
		"README":      "",
	} {
		if got := attachmentTypeLabel(name); got != want {
			t.Errorf("attachmentTypeLabel(%q) = %q, want %q", name, got, want)
		}
	}
}

// A mismatch seen in the reader window keeps the reading pane from opening
// the file: a copy saved before it, and one saved after the window closed.
func TestViewerMismatchBlocksOpenInEveryWindowOfTheMessage(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, saver := viewerHarness(t, viewerFile{"notes.txt", "text/plain", []byte{'o', 'k', 0xff, 0xfe}})
	host := &fakePopoutHost{t: t}
	h.view.opts.PopoutHost = host
	main := h.view.mainReader
	saver.setSavePath("/tmp/notes.txt")
	saveInMain := func() {
		t.Helper()
		h.view.commit(func() { delete(main.detail.savedAttachments, "att-0") })
		chooseAttachmentMenuItem(t, tt, "notes.txt", "Save as…")
		waitMailUntil(t, tt, func() bool {
			_, ok := main.detail.savedAttachments["att-0"]
			return ok && !main.detail.attachSaveActive
		}, "the save")
	}
	saveInMain()
	if main.detail.savedAttachments["att-0"].policy == domainmail.OpenPolicyBlocked {
		t.Fatal("a text file saved before any preview is already blocked")
	}

	h.view.commit(h.view.popOutReader)
	tt.Frame()
	rt := host.only().tester()
	rt.Frame()
	popped := h.view.popped
	openViewerOn(t, rt, "notes.txt")
	waitMailUntil(t, tt, func() bool { return popped.viewer.phase == viewerMismatch }, "the mismatch in the reader window")

	if got := main.detail.savedAttachments["att-0"].policy; got != domainmail.OpenPolicyBlocked {
		t.Fatalf("policy of the copy saved before the mismatch = %v, want blocked", got)
	}
	host.only().userClose()
	tt.Frame()
	saveInMain()
	if got := main.detail.savedAttachments["att-0"].policy; got != domainmail.OpenPolicyBlocked {
		t.Fatalf("policy of the copy saved after the mismatch = %v, want blocked", got)
	}
}

// The viewer covers the reader's attachment list, so a save refused there for
// sign-in shows its notice in the viewer, and in the reader once it closes.
func TestViewerShowsTheSignInNoticeOfASaveItRefused(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, saver := viewerHarness(t, viewerFile{"notes.txt", "text/plain", []byte("signed out notes")})
	openViewerOn(t, tt, "notes.txt")
	waitViewerPhase(t, h, tt, viewerReady)
	h.provider.DownloadAttachmentFn = func(domainmail.FolderReference, domainshared.MessageID, domainmail.AttachmentID) ([]byte, error) {
		return nil, errors.Join(errors.New("rejected"), appshared.ErrSignInRequired)
	}
	saver.setSavePath("/tmp/notes.txt")
	if err := tt.Click("Save as…"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Sign-in is required before downloading attachments.") }, "the refused save")
	tt.Frame()

	const msg = "Sign-in is required before downloading attachments."
	viewer, _ := tt.AccessNamed("Attachment preview")
	notice, ok := tt.AccessNamed(msg)
	if !ok || !viewer.Bounds.Contains(ui.Point{X: notice.Bounds.X + 1, Y: notice.Bounds.Y + 1}) {
		t.Fatalf("the viewer does not show the sign-in notice (shown=%v at %v, viewer at %v)", ok, notice.Bounds, viewer.Bounds)
	}
	if n := countText(tt, msg); n != 1 {
		t.Fatalf("the sign-in notice shows %d times with the viewer open, want once", n)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if n := countText(tt, msg); n != 1 {
		t.Fatalf("the sign-in notice shows %d times after the viewer closed, want once", n)
	}
}

// The viewer keeps the main window's shortcuts working while it holds the
// keyboard.
func TestViewerRunsTheWindowShortcuts(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	ran := 0
	h, tt, _ := viewerHarnessWith(t, func(o *Options) {
		o.ModalShortcuts = []components.ModalShortcut{{Mods: ui.Cmd, Key: ui.Key1, Run: func() { ran++ }}}
	}, viewerFile{"notes.txt", "text/plain", []byte("shortcut notes")})
	openViewerOn(t, tt, "notes.txt")
	waitViewerPhase(t, h, tt, viewerReady)
	tt.Key(ui.Cmd, ui.Key1)
	tt.Frame()
	if ran != 1 {
		t.Fatalf("Cmd+1 ran %d times with the viewer open, want once", ran)
	}
}

func TestNumericColumnsAreThoseWhoseFilledCellsAreAllPlainNumbers(t *testing.T) {
	t.Parallel()
	text := "Name,Total,Delta,Mixed,Empty,Code\n" +
		"A,\"182,400\",+13600,12,,007\n" +
		"B,1.5,-4400,n/a,,x1\n" +
		"C,,0.25,3,,\n"
	table := parsePreviewTable(text, ',')
	if table == nil {
		t.Fatal("the CSV did not parse")
	}
	want := []bool{false, true, true, false, false, false}
	if !slices.Equal(table.numeric, want) {
		t.Fatalf("numeric = %v, want %v", table.numeric, want)
	}
	// Every cell is as the file has it, so nothing shows rounded or regrouped.
	for _, cell := range []struct {
		row, col int
		text     string
	}{{0, 1, "182,400"}, {0, 2, "+13600"}, {0, 5, "007"}, {1, 1, "1.5"}, {2, 2, "0.25"}} {
		if got := table.rows[cell.row].cells[cell.col]; got != cell.text {
			t.Errorf("cell %d,%d = %q, want %q", cell.row, cell.col, got, cell.text)
		}
	}
}

func TestViewerMetaNamesTheTypeAndTheEncodingOfASource(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := viewerHarness(t,
		viewerFile{"notes.md", "text/markdown", []byte("# Notes\n")},
		viewerFile{"service.yaml", "text/yaml", []byte("name: ledger\n")},
		viewerFile{"budget.csv", "text/csv", []byte("Team,Owner\nPlatform,Ada\n")},
	)
	for _, tc := range []struct{ file, meta string }{
		{"notes.md", "Markdown · 8 B"},
		{"service.yaml", "YAML · 13 B · UTF-8"},
		{"budget.csv", "CSV · 24 B · 1 rows · 2 cols"},
	} {
		openViewerOn(t, tt, tc.file)
		waitViewerPhase(t, h, tt, viewerReady)
		// HasText matches a part of a text, and the meta line must be exactly this.
		if !slices.Contains(tt.Texts(), tc.meta) {
			t.Errorf("%s: no %q in %q", tc.file, tc.meta, tt.Texts())
		}
		h.view.commit(h.view.mainReader.viewer.close)
		tt.Frame()
	}
}

func TestViewerUnsupportedCardNamesTheFileAndItsSize(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := viewerHarness(t, viewerFile{"Q4-plan.pdf", "application/pdf", []byte("%PDF-1.7\n")})
	count := func(want string) (n int) {
		for _, text := range tt.Texts() {
			if text == want {
				n++
			}
		}
		return n
	}
	namesBefore, metasBefore := count("Q4-plan.pdf"), count("PDF · 9 B")
	openViewerOn(t, tt, "Q4-plan.pdf")
	waitViewerPhase(t, h, tt, viewerUnsupported)
	// The header says it, and so does the card under its tile.
	if count("Q4-plan.pdf") < namesBefore+2 || count("PDF · 9 B") < metasBefore+2 {
		t.Fatalf("the card does not name the file and give its type and size; texts=%q", tt.Texts())
	}
}

func TestViewerCsvHeaderNamesEachColumnAndNumbersAreNarrowerThanText(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	csv := "Department,Owner,Q3 actual,Delta\n" +
		"Platform,Ada Example,\"182,400\",+13600\n" +
		"Payments,Marcus Example,148250,-4400\n"
	h, tt, _ := viewerHarness(t, viewerFile{"budget.csv", "text/csv", []byte(csv)})
	openViewerOn(t, tt, "budget.csv")
	waitViewerPhase(t, h, tt, viewerReady)

	widths := map[string]float32{}
	for _, name := range []string{"Department", "Owner", "Q3 actual", "Delta"} {
		info, ok := tt.AccessByRole(ui.RoleColumnHeader, name)
		if !ok {
			t.Fatalf("no column header named %q; texts=%q", name, tt.Texts())
		}
		widths[name] = info.Bounds.W
	}
	for _, text := range []string{"Department", "Owner"} {
		for _, number := range []string{"Q3 actual", "Delta"} {
			if widths[text] <= widths[number] {
				t.Errorf("%s is %v wide, not wider than the number column %s at %v", text, widths[text], number, widths[number])
			}
		}
	}
}

func TestViewerSourceKeepsEveryLineNumberQuietAndSpacesTheTextFromTheGutter(t *testing.T) {
	for name, dark := range map[string]bool{"light": false, "dark": true} {
		t.Run(name, func(t *testing.T) {
			h, tt, _ := viewerHarness(t, viewerFile{"service.yaml", "text/yaml", []byte("name: ledger\nreplicas: 3\nports:\n  - 8080\n")})
			tt.SetDark(dark)
			openViewerOn(t, tt, "service.yaml")
			waitViewerPhase(t, h, tt, viewerReady)
			// The viewer fades in, and the pixels are read once it has stopped.
			settleMotion(t, tt)
			card, ok := tt.AccessNamed("Attachment source")
			if !ok {
				t.Fatalf("no source card; texts %q", tt.Texts())
			}
			img := tt.Image()
			x0, y0 := int(card.Bounds.X), int(card.Bounds.Y)
			bg := img.RGBAAt(x0+5, y0+5)
			// ink is how far a pixel is from the card, so that the numbers compare in either theme.
			ink := func(x, y int) int {
				c := img.RGBAAt(x, y)
				d := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
				return d(c.R, bg.R) + d(c.G, bg.G) + d(c.B, bg.B)
			}
			rowInk := func(y1, y2 int) (best int) {
				for y := y1; y < y2; y++ {
					for x := x0 + 10; x < x0+50; x++ {
						best = max(best, ink(x, y))
					}
				}
				return best
			}
			line1, line2 := rowInk(y0+2, y0+22), rowInk(y0+23, y0+42)
			if line1 == 0 || line2 == 0 || max(line1-line2, line2-line1) > 12 {
				t.Errorf("line number ink %d on the first line and %d on the second, want the same", line1, line2)
			}
			// The gutter's hairline is the first column past the numbers that differs from the card.
			rule := 0
			for x := x0 + 50; x < x0+120; x++ {
				if ink(x, y0+300) > 0 {
					rule = x
					break
				}
			}
			text := 0
			for x := rule + 2; x < rule+80; x++ {
				if ink(x, y0+12) > 0 || ink(x, y0+13) > 0 || ink(x, y0+14) > 0 {
					text = x
					break
				}
			}
			if rule == 0 || text-rule < 16 {
				t.Errorf("the text starts %d px past the gutter rule at x %d, want at least 16", text-rule, rule)
			}
		})
	}
}
