// Package icons holds the icons of the interface as embedded SVG files, parsed
// once at start-up and shared by every view as a [ui.SVG].
//
// The files under assets are the regular weight of Phosphor Icons, copied
// unchanged. The first set came from the @phosphor-icons/core 2.1.1 npm
// tarball whose SHA-256 is
// 313332be6190b724da24107addd781799b48bf76b13963f24501112ffe1baadd. The icons
// the Hybrid redesign added (window chrome, sidebar, pop-out, address book,
// composer formatting and the rest of that set) came from the "SVGs Flat/regular"
// folder of https://phosphoricons.com/assets/phosphor-icons.zip, whose SHA-256
// is d4dabb1e4c5aeb67ed67d9dc3f47d8b9e7c57cff37d9c35da75a1fc17eaa11ea. The
// flat files of the two sources are byte-identical for every icon both ship.
// The attachment viewer's image, table, corners-out and arrow-clockwise icons
// came from the 2.1.1 tarball.
// Phosphor has no folder-move glyph, so FolderMove is "folders.svg". Phosphor
// Icons is MIT licensed, and assets/LICENSE is its license text. Only the icons the
// interface uses are vendored.
//
// Each icon draws in the current text color, so [ui.Icon] tints it with
// TextColor and sizes it with FontSize. The package imports nothing of the
// application, so any view may use it.
package icons
