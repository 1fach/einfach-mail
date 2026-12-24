package icons

import (
	"embed"
	"fmt"

	"github.com/egoist/mygo/ui"
)

//go:embed assets/*.svg
var assetsFS embed.FS

type entry struct {
	name string
	file string
	svg  *ui.SVG
}

// catalog lets tests check that the assets and the exported icons match one to
// one.
var catalog []entry

// register panics at start-up on a missing or malformed asset, which is a
// programming error.
func register(name, file string) *ui.SVG {
	data, err := assetsFS.ReadFile("assets/" + file)
	if err != nil {
		panic(fmt.Sprintf("icons: %s: %v", name, err))
	}
	svg := ui.MustParseSVG(data)
	catalog = append(catalog, entry{name: name, file: file, svg: svg})
	return svg
}

var (
	AddressBook  = register("AddressBook", "address-book.svg")
	Archive      = register("Archive", "archive.svg")
	Bell         = register("Bell", "bell.svg")
	Calendar     = register("Calendar", "calendar-blank.svg")
	Check        = register("Check", "check.svg")
	CheckCircle  = register("CheckCircle", "check-circle.svg")
	ChevronLeft  = register("ChevronLeft", "caret-left.svg")
	ChevronRight = register("ChevronRight", "caret-right.svg")
	Close        = register("Close", "x.svg")
	Code         = register("Code", "code.svg")
	Compose      = register("Compose", "note-pencil.svg")
	Copy         = register("Copy", "copy.svg")
	CornersOut   = register("CornersOut", "corners-out.svg")
	DockIn       = register("DockIn", "dock-in.svg")
	Download     = register("Download", "download.svg")
	Drafts       = register("Drafts", "file-text.svg")
	Envelope     = register("Envelope", "envelope-simple.svg")
	EnvelopeOpen = register("EnvelopeOpen", "envelope-open.svg")
	Exclamation  = register("Exclamation", "exclamation-mark.svg")
	Eye          = register("Eye", "eye.svg")
	Flag         = register("Flag", "flag.svg")
	Flask        = register("Flask", "flask.svg")
	Folder       = register("Folder", "folder.svg")
	FolderMinus  = register("FolderMinus", "folder-minus.svg")
	FolderMove   = register("FolderMove", "folder-move.svg")
	Forward      = register("Forward", "arrow-bend-up-right.svg")
	GridFour     = register("GridFour", "grid-four.svg")
	Image        = register("Image", "image.svg")
	Inbox        = register("Inbox", "tray.svg")
	Info         = register("Info", "info.svg")
	Link         = register("Link", "link.svg")
	ListBullets  = register("ListBullets", "list-bullets.svg")
	ListNumbers  = register("ListNumbers", "list-numbers.svg")
	Menu         = register("Menu", "list.svg")
	// Minus is no window glyph. design/blocks/attachment-viewer.elyx imports
	// minus.svg as the zoom out glyph.
	Minus             = register("Minus", "minus.svg")
	More              = register("More", "dots-three.svg")
	Move              = register("Move", "arrow-right.svg")
	Paperclip         = register("Paperclip", "paperclip.svg")
	Plus              = register("Plus", "plus.svg")
	PopOut            = register("PopOut", "open-external.svg")
	Question          = register("Question", "question.svg")
	Quotes            = register("Quotes", "quotes.svg")
	Reply             = register("Reply", "arrow-bend-up-left.svg")
	ReplyAll          = register("ReplyAll", "arrow-bend-double-up-left.svg")
	Rotate            = register("Rotate", "arrow-clockwise.svg")
	Search            = register("Search", "magnifying-glass.svg")
	Send              = register("Send", "paper-plane-tilt.svg")
	Server            = register("Server", "hard-drives.svg")
	Settings          = register("Settings", "gear.svg")
	Shield            = register("Shield", "shield.svg")
	ShieldWarning     = register("ShieldWarning", "shield-warning.svg")
	SidebarCollapse   = register("SidebarCollapse", "sidebar-collapse.svg")
	SidebarExpand     = register("SidebarExpand", "sidebar-expand.svg")
	Sun               = register("Sun", "sun.svg")
	Sync              = register("Sync", "arrows-clockwise.svg")
	Table             = register("Table", "table.svg")
	Tag               = register("Tag", "tag.svg")
	TextBold          = register("TextBold", "text-b.svg")
	TextHeading       = register("TextHeading", "text-h.svg")
	TextItalic        = register("TextItalic", "text-italic.svg")
	TextStrikethrough = register("TextStrikethrough", "text-strikethrough.svg")
	TextUnderline     = register("TextUnderline", "text-underline.svg")
	Trash             = register("Trash", "trash.svg")
	User              = register("User", "user.svg")
	Warning           = register("Warning", "warning.svg")
	WindowClose       = register("WindowClose", "window-close.svg")
	WindowMaximize    = register("WindowMaximize", "window-maximize.svg")
	WindowMinimize    = register("WindowMinimize", "window-minimize.svg")
	WindowRestore     = register("WindowRestore", "window-restore.svg")
	XCircle           = register("XCircle", "x-circle.svg")
)
