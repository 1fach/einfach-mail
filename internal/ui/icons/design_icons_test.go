package icons

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const designIconsDir = "../../../design/assets/icons"

// designOnly is the one design icon with no asset: MyGo's own spinner draws
// loading.
const designOnly = "spinner.svg"

// bulletDots is the one change besides the stroke color: the three bullets of
// the list icon are filled, so they read as dots.
const bulletDots = `<circle fill="currentColor" `

// asAsset is a design icon as the app draws it: stroked in the current color.
func asAsset(design string) string {
	return strings.ReplaceAll(strings.TrimSpace(design), `stroke="#000"`, `stroke="currentColor"`)
}

func TestDesignIconsMatchAssets(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(designIconsDir, "*.svg"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no design icons under %s: %v", designIconsDir, err)
	}
	used := map[string]bool{}
	for _, e := range catalog {
		used[e.file] = true
	}
	for _, path := range files {
		name := filepath.Base(path)
		if name == designOnly {
			continue
		}
		t.Run(name, func(t *testing.T) {
			design, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			asset, err := assetsFS.ReadFile("assets/" + name)
			if err != nil {
				t.Fatalf("design icon %s has no asset: %v", name, err)
			}
			want, got := asAsset(string(design)), strings.TrimSpace(string(asset))
			if name == "list-bullets.svg" {
				if strings.Count(got, bulletDots) != 3 {
					t.Errorf("%s must fill its three bullets", name)
				}
				got = strings.ReplaceAll(got, bulletDots, "<circle ")
			}
			if got != want {
				t.Errorf("assets/%s differs from the design file\nasset:  %s\ndesign: %s", name, got, want)
			}
			if !used[name] {
				t.Errorf("no icon uses assets/%s", name)
			}
		})
	}
}
