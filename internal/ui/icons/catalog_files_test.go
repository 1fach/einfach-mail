package icons

import "testing"

func TestIconsUseTheirChosenPhosphorFiles(t *testing.T) {
	want := map[string]string{
		"WindowMinimize":    "minus.svg",
		"WindowMaximize":    "square.svg",
		"WindowRestore":     "browsers.svg",
		"SidebarCollapse":   "sidebar.svg",
		"SidebarExpand":     "sidebar-simple.svg",
		"AddressBook":       "address-book.svg",
		"Download":          "download-simple.svg",
		"PopOut":            "arrow-square-out.svg",
		"DockIn":            "arrow-square-in.svg",
		"FolderMinus":       "folder-minus.svg",
		"FolderMove":        "folders.svg",
		"Question":          "question.svg",
		"GridFour":          "squares-four.svg",
		"Check":             "check.svg",
		"TextBold":          "text-b.svg",
		"TextItalic":        "text-italic.svg",
		"TextUnderline":     "text-underline.svg",
		"TextStrikethrough": "text-strikethrough.svg",
		"Code":              "code.svg",
		"ListBullets":       "list-bullets.svg",
		"ListNumbers":       "list-numbers.svg",
		"Quotes":            "quotes.svg",
		"Link":              "link.svg",
		"Image":             "image.svg",
		"Table":             "table.svg",
		"CornersOut":        "corners-out.svg",
		"Rotate":            "arrow-clockwise.svg",
	}
	got := map[string]string{}
	for _, e := range catalog {
		got[e.name] = e.file
	}
	for name, file := range want {
		if got[name] != file {
			t.Errorf("%s uses %q, want %q", name, got[name], file)
		}
	}
}
