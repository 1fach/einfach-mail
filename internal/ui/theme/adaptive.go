package theme

import (
	"reflect"
	"sync"

	s "github.com/egoist/mygo/style"
)

// Of returns the tokens of the interface: every color shows its light or its
// dark side with the theme it is painted in, so a style made once follows the
// window's appearance, or that of the [ui.Themed] region it sits in.
//
// Such a color has no channels to read. Compute contrast, or a color for
// something MyGo does not paint, from [For].
func Of() Palette { return adaptiveTokens() }

var adaptiveTokens = sync.OnceValue(func() Palette {
	p := adaptive(Light(), Dark())
	p.adaptive = true
	return p
})

// adaptive returns light with each of its colors paired with dark's.
func adaptive[T any](light, dark T) T {
	pairColors(reflect.ValueOf(&light).Elem(), reflect.ValueOf(dark))
	return light
}

func pairColors(light, dark reflect.Value) {
	if l, ok := light.Addr().Interface().(*s.Color); ok {
		*l = pair(*l, dark.Interface().(s.Color))
		return
	}
	switch light.Kind() {
	case reflect.Struct:
		for i := range light.NumField() {
			if light.Type().Field(i).IsExported() {
				pairColors(light.Field(i), dark.Field(i))
			}
		}
	case reflect.Array:
		for i := range light.Len() {
			pairColors(light.Index(i), dark.Index(i))
		}
	}
}

// pair is [s.LightDark], but gives a color and its translucent washes one pair
// when both sides have the same alpha. A program has only 224 pairs, and
// LightDark shows the light color past them without a word.
func pair(light, dark s.Color) s.Color {
	if light.A != dark.A || light.A == 0 || light.A == 255 {
		return s.LightDark(light, dark)
	}
	alpha := light.A
	light.A, dark.A = 255, 255
	c := s.LightDark(light, dark)
	c.A = alpha
	return c
}
