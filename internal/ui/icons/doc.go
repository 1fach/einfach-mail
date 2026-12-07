// Package icons holds the icons of the interface as embedded SVG files, parsed
// once at start-up and shared by every view as a [ui.SVG].
//
// The files under assets are the regular weight of @phosphor-icons/core 2.1.1,
// copied unchanged from the npm tarball whose SHA-256 is
// 313332be6190b724da24107addd781799b48bf76b13963f24501112ffe1baadd. Phosphor
// Icons is MIT licensed; assets/LICENSE is its license text. Only the icons the
// interface uses are vendored.
//
// Each icon draws in the current text color, so [ui.Icon] tints it with
// TextColor and sizes it with FontSize. The package imports nothing of the
// application, so any view may use it.
package icons
