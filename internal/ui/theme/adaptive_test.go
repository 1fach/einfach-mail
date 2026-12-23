package theme

import (
	"fmt"
	"reflect"
	"testing"

	s "github.com/egoist/mygo/style"
)

// eachColor calls fn with the matching colors of three values of one type.
func eachColor(path string, got, light, dark reflect.Value, fn func(path string, got, light, dark s.Color)) {
	if c, ok := got.Interface().(s.Color); ok {
		fn(path, c, light.Interface().(s.Color), dark.Interface().(s.Color))
		return
	}
	switch got.Kind() {
	case reflect.Struct:
		for i := range got.NumField() {
			if f := got.Type().Field(i); f.IsExported() {
				eachColor(path+"."+f.Name, got.Field(i), light.Field(i), dark.Field(i), fn)
			}
		}
	case reflect.Array:
		for i := range got.Len() {
			eachColor(fmt.Sprintf("%s[%d]", path, i), got.Index(i), light.Index(i), dark.Index(i), fn)
		}
	}
}

// TestEveryTokenHasBothSides guards MyGo's limit of 224 light and dark pairs:
// past it a color silently stays light.
func TestEveryTokenHasBothSides(t *testing.T) {
	tokens, light, dark := Of(), Light(), Dark()
	pairs := map[[2]s.Color]bool{}
	check := func(name string, got, l, d any) {
		eachColor(name, reflect.ValueOf(got), reflect.ValueOf(l), reflect.ValueOf(d), func(path string, got, l, d s.Color) {
			gotLight, gotDark, ok := got.Pair()
			if !ok {
				if l != d {
					t.Errorf("%s has one side only, want light %+v and dark %+v", path, l, d)
				}
				return
			}
			pairs[[2]s.Color{gotLight, gotDark}] = true
			if got.A != 255 {
				gotLight.A, gotDark.A = got.A, got.A
			}
			if gotLight != l || gotDark != d {
				t.Errorf("%s shows %+v and %+v, want %+v and %+v", path, gotLight, gotDark, l, d)
			}
		})
	}
	check("palette", tokens, light, dark)
	for i := -1; i <= CalendarColorCount; i++ {
		check(fmt.Sprintf("calendar %d", i), tokens.CalendarColors(i), light.CalendarColors(i), dark.CalendarColors(i))
	}
	for i := -1; i <= CategoryPresetCount; i++ {
		check(fmt.Sprintf("category %d", i), tokens.CategoryColors(i), light.CategoryColors(i), dark.CategoryColors(i))
	}
	t.Logf("%d pairs", len(pairs))
	if len(pairs) > 200 {
		t.Errorf("%d pairs, want at most 200 of MyGo's 224 so that new tokens have room", len(pairs))
	}
}
