package mail

import (
	"bytes"
	"encoding/csv"
	"errors"
	"image"
	_ "image/gif" // image.DecodeConfig reads GIF
	_ "image/jpeg"
	_ "image/png"
	"io"
	"path"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/bmp" // ui.DecodeBitmap decodes BMP
	_ "golang.org/x/image/webp"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
)

const (
	maxPreviewTableRows    = 5000
	maxPreviewTableColumns = 64
)

// decodedPreview is a fetched attachment made ready to draw, off the UI
// thread. Only the fields of its kind are set.
type decodedPreview struct {
	kind  domainmail.AttachmentPreviewKind
	image *ui.Bitmap
	// text is the source of text, Markdown and tables.
	text string
	// table is nil when the source does not parse within the table limits, so
	// the viewer shows the source alone.
	table *previewTable
}

type previewTable struct {
	header []string
	rows   []previewTableRow
	// numeric marks the columns whose every filled cell is a plain number.
	numeric []bool
}

type previewTableRow struct {
	index int
	cells []string
}

// decodePreview makes checked bytes ready to draw. Text and tables keep only
// what they decode. A bitmap keeps the image's bytes to decode it again, so
// they go with the bitmap as the viewer drops the preview.
func decodePreview(loaded appmail.AttachmentPreview, name string) (decodedPreview, error) {
	data := loaded.Bytes()
	switch kind := loaded.Kind(); kind {
	case domainmail.PreviewImage:
		bitmap, err := decodePreviewImage(data)
		return decodedPreview{kind: kind, image: bitmap}, err
	case domainmail.PreviewTable:
		text := string(data)
		return decodedPreview{kind: kind, text: text, table: parsePreviewTable(text, tableSeparator(name))}, nil
	default:
		return decodedPreview{kind: kind, text: string(data)}, nil
	}
}

// decodePreviewImage reads the declared size first, so a small file that would
// expand into a huge bitmap is refused before its pixels are decoded.
func decodePreviewImage(data []byte) (*ui.Bitmap, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, domainmail.ErrAttachmentPreviewMismatch
	}
	if err := domainmail.CheckPreviewImageSize(cfg.Width, cfg.Height); err != nil {
		return nil, err
	}
	bitmap, err := ui.DecodeBitmap(data)
	if err != nil {
		return nil, domainmail.ErrAttachmentPreviewMismatch
	}
	return bitmap, nil
}

func tableSeparator(name string) rune {
	if strings.EqualFold(path.Ext(name), ".tsv") {
		return '\t'
	}
	return ','
}

// parsePreviewTable returns nil when the text is not well-formed CSV or TSV, or
// goes past the row or column limit. The first record is the header.
func parsePreviewTable(text string, separator rune) *previewTable {
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord = -1
	r.Comma = separator
	var records [][]string
	width := 0
	for {
		record, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		// The header comes on top of maxPreviewTableRows rows.
		if err != nil || len(records) > maxPreviewTableRows || len(record) > maxPreviewTableColumns {
			return nil
		}
		records = append(records, record)
		width = max(width, len(record))
	}
	if len(records) == 0 {
		return nil
	}
	table := &previewTable{header: padRecord(records[0], width)}
	for i, record := range records[1:] {
		table.rows = append(table.rows, previewTableRow{index: i, cells: padRecord(record, width)})
	}
	table.numeric = numericColumns(table.rows, width)
	return table
}

// plainNumber is an optional sign, digits that may hold commas, and an
// optional decimal part. The cell keeps its text as the file has it.
var plainNumber = regexp.MustCompile(`^[+-]?[0-9][0-9,]*(\.[0-9]+)?$`)

// numericColumns marks the columns with at least one filled cell where all
// the filled cells are plain numbers.
func numericColumns(rows []previewTableRow, width int) []bool {
	numeric := make([]bool, width)
	for col := range numeric {
		filled := false
		numeric[col] = true
		for _, row := range rows {
			cell := strings.TrimSpace(row.cells[col])
			if cell == "" {
				continue
			}
			filled = true
			if !plainNumber.MatchString(cell) {
				numeric[col] = false
				break
			}
		}
		numeric[col] = numeric[col] && filled
	}
	return numeric
}

func padRecord(record []string, width int) []string {
	if len(record) == width {
		return record
	}
	return append(record, make([]string, width-len(record))...)
}
