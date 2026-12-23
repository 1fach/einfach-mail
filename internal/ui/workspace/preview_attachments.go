package workspace

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"
	"sync"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// previewAttachment is a synthetic file the offline preview lists on every
// message that has attachments: one of each kind the viewer draws, and a PDF it
// only offers to save.
type previewAttachment struct {
	id, name, contentType string
	data                  func() []byte
}

var previewAttachments = []previewAttachment{
	{"preview-att-chart", "q4-latency-chart.png", "image/png", previewChartPNG},
	{"preview-att-notes", "release-notes.md", "text/markdown", func() []byte { return []byte(previewReleaseNotes) }},
	{"preview-att-budget", "budget-q4.csv", "text/csv", func() []byte { return []byte(previewBudgetCSV) }},
	{"preview-att-config", "deploy.yaml", "application/yaml", func() []byte { return []byte(previewDeployYAML) }},
	{"preview-att-plan", "Q4-plan.pdf", "application/pdf", func() []byte { return []byte("%PDF-1.7\n%synthetic\n") }},
}

var previewAttachmentBytes = sync.OnceValue(func() map[string][]byte {
	data := make(map[string][]byte, len(previewAttachments))
	for _, att := range previewAttachments {
		data[att.id] = att.data()
	}
	return data
})

func previewAttachmentList() []domainmail.Attachment {
	list := make([]domainmail.Attachment, 0, len(previewAttachments))
	for _, att := range previewAttachments {
		id, err := domainmail.NewAttachmentID(att.id)
		if err != nil {
			panic(err)
		}
		size := int64(len(previewAttachmentBytes()[att.id]))
		attachment, err := domainmail.NewAttachment(id, att.name, att.contentType, domainshared.Some(size), domainmail.AttachmentKindFile, false)
		if err != nil {
			panic(err)
		}
		list = append(list, attachment)
	}
	return list
}

func previewAttachmentData(id domainmail.AttachmentID) ([]byte, error) {
	data, ok := previewAttachmentBytes()[id.Value()]
	if !ok {
		return nil, appmail.ErrAttachmentNotFound
	}
	return bytes.Clone(data), nil
}

// previewChartPNG draws a weekly bar chart with a target line.
func previewChartPNG() []byte {
	const w, h = 1600, 900
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	grid := color.RGBA{0xe5, 0xe7, 0xeb, 0xff}
	for y := 160; y <= 800; y += 160 {
		draw.Draw(img, image.Rect(120, y, 1520, y+2), image.NewUniform(grid), image.Point{}, draw.Src)
	}
	bar := color.RGBA{0x1f, 0x6f, 0xeb, 0xff}
	values := []int{310, 325, 302, 290, 274, 281, 261, 246, 239, 231, 243, 226, 221}
	for i, v := range values {
		x := 150 + i*105
		top := 800 - (v-100)*640/300
		draw.Draw(img, image.Rect(x, top, x+64, 800), image.NewUniform(bar), image.Point{}, draw.Src)
	}
	target := 800 - 150*640/300
	draw.Draw(img, image.Rect(120, target, 1520, target+4), image.NewUniform(color.RGBA{0xd9, 0x48, 0x1b, 0xff}), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

var previewReleaseNotes = strings.TrimSpace(`
# Release notes, 4.2

The latency work landed this quarter. Read the [rollout guide](https://example.test/rollout) before you upgrade.

## Highlights

- p95 latency is below the 250 ms target for the last five weeks.
- The new cache warms in **under a minute**.
- Old dashboards move to the archive on Friday.

## Upgrade

1. Drain the canary pool.
2. Apply ` + "`deploy.yaml`" + `.
3. Watch the error budget for one hour.

> Questions go to the platform channel.
`) + "\n"

var previewBudgetCSV = strings.TrimSpace(`
Department,Owner,Q3 actual,Q4 forecast,Delta
Platform,Ada Lin,182400,196000,+13600
Payments,Marcus Chen,148250,151900,+3650
Data,Elena Rostova,131700,127300,-4400
Security,Samira Patel,96800,112500,+15700
Mobile,Jonas Berg,88150,90400,+2250
Web,Priya Nair,84600,81200,-3400
Support tooling,Tomás Ruiz,52300,55800,+3500
Developer experience,Lena Vogt,47900,53100,+5200
Quality,Ken Ito,44750,43900,-850
Design systems,Maya Okafor,39200,41600,+2400
`) + "\n"

var previewDeployYAML = strings.TrimSpace(`
service: latency-api
replicas: 6
rollout:
  strategy: canary
  steps: [5, 25, 100]
cache:
  warm: true
  ttl: 300s
`) + "\n"
