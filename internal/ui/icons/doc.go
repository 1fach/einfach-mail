// Package icons holds the icons of the interface as embedded SVG files, parsed
// once at start-up and shared by every view as a [ui.SVG].
//
// The files under assets come from two sources.
//
// Most are the regular weight of Phosphor Icons, copied unchanged. The first
// set came from the @phosphor-icons/core 2.1.1 npm tarball whose SHA-256 is
// 313332be6190b724da24107addd781799b48bf76b13963f24501112ffe1baadd. The icons
// the Hybrid redesign added came from the "SVGs Flat/regular" folder of
// https://phosphoricons.com/assets/phosphor-icons.zip, whose SHA-256 is
// d4dabb1e4c5aeb67ed67d9dc3f47d8b9e7c57cff37d9c35da75a1fc17eaa11ea. The flat
// files of the two sources are byte-identical for every icon both ship.
// Phosphor Icons is MIT licensed, and assets/LICENSE is its license text.
//
// The rest are the stroke drawings of design/assets/icons, which the design
// draws itself where Phosphor has no match: the window caption glyphs, the
// address book, the sidebar toggles, dock in, move to folder, the composer
// formatting set, check, eye and the others in that folder. Every design icon
// but the spinner, which MyGo draws, is an asset of the same name. It differs
// from the design file only in stroking with the current color instead of
// black, and in the filled bullets of the list icon. A test keeps each of them
// equal to its design file.
//
// Only the icons the interface uses are vendored. Each icon draws in the
// current text color, so [ui.Icon] tints it with TextColor and sizes it with
// FontSize. The package imports nothing of the application, so any view may
// use it.
package icons
