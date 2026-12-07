package icons

import (
	"embed"
	"fmt"

	"github.com/egoist/mygo/ui"
)

//go:embed assets/*.svg
var assetsFS embed.FS

// entry ties an exported icon to the asset it was parsed from.
type entry struct {
	name string
	file string
	svg  *ui.SVG
}

// catalog lists every exported icon, so tests can check that the assets and
// the exported icons match one to one.
var catalog []entry

// register parses an embedded asset once and records it in the catalog. A
// missing or malformed asset is a programming error, so it panics at start-up.
func register(name, file string) *ui.SVG {
	data, err := assetsFS.ReadFile("assets/" + file)
	if err != nil {
		panic(fmt.Sprintf("icons: %s: %v", name, err))
	}
	svg := ui.MustParseSVG(data)
	catalog = append(catalog, entry{name: name, file: file, svg: svg})
	return svg
}

// The icons, named for what they show in the interface.
var (
	Archive       = register("Archive", "archive.svg")
	Bell          = register("Bell", "bell.svg")
	Calendar      = register("Calendar", "calendar-blank.svg")
	CheckCircle   = register("CheckCircle", "check-circle.svg")
	ChevronLeft   = register("ChevronLeft", "caret-left.svg")
	ChevronRight  = register("ChevronRight", "caret-right.svg")
	Close         = register("Close", "x.svg")
	Compose       = register("Compose", "note-pencil.svg")
	Copy          = register("Copy", "copy.svg")
	Drafts        = register("Drafts", "file-text.svg")
	Envelope      = register("Envelope", "envelope-simple.svg")
	EnvelopeOpen  = register("EnvelopeOpen", "envelope-open.svg")
	Exclamation   = register("Exclamation", "exclamation-mark.svg")
	Flag          = register("Flag", "flag.svg")
	Flask         = register("Flask", "flask.svg")
	Folder        = register("Folder", "folder.svg")
	Forward       = register("Forward", "arrow-bend-up-right.svg")
	Inbox         = register("Inbox", "tray.svg")
	Info          = register("Info", "info.svg")
	Menu          = register("Menu", "list.svg")
	More          = register("More", "dots-three.svg")
	Move          = register("Move", "arrow-right.svg")
	Paperclip     = register("Paperclip", "paperclip.svg")
	Plus          = register("Plus", "plus.svg")
	Reply         = register("Reply", "arrow-bend-up-left.svg")
	ReplyAll      = register("ReplyAll", "arrow-bend-double-up-left.svg")
	Search        = register("Search", "magnifying-glass.svg")
	Send          = register("Send", "paper-plane-tilt.svg")
	Server        = register("Server", "hard-drives.svg")
	Settings      = register("Settings", "gear.svg")
	Shield        = register("Shield", "shield.svg")
	ShieldWarning = register("ShieldWarning", "shield-warning.svg")
	Sun           = register("Sun", "sun.svg")
	Sync          = register("Sync", "arrows-clockwise.svg")
	Tag           = register("Tag", "tag.svg")
	Trash         = register("Trash", "trash.svg")
	User          = register("User", "user.svg")
	Warning       = register("Warning", "warning.svg")
	XCircle       = register("XCircle", "x-circle.svg")
)
