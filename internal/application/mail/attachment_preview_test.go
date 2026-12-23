package mail_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func TestLoadAttachmentPreviewReturnsCheckedBytes(t *testing.T) {
	t.Parallel()
	wf, provider, _, _, folder := newAttachmentWorkflowFixture(t)
	att := makeAttachment(t, "att-1", "budget.csv", "text/csv", domainshared.Some(int64(8)), domainmail.AttachmentKindFile)
	provider.AttachmentBytesByID = map[string][]byte{"att-1": []byte("a,b\n1,2\n")}

	preview, err := wf.LoadAttachmentPreview(context.Background(), folder, applicationtest.MessageID("msg-1"), att)
	if err != nil {
		t.Fatalf("LoadAttachmentPreview: %v", err)
	}
	if preview.Kind() != domainmail.PreviewTable || !bytes.Equal(preview.Bytes(), []byte("a,b\n1,2\n")) {
		t.Fatalf("preview = kind %v, %d bytes", preview.Kind(), len(preview.Bytes()))
	}
	if got := fmt.Sprintf("%v %+v %#v %s", preview, preview, preview, preview) + preview.String() + preview.GoString(); bytes.Contains([]byte(got), []byte("1,2")) {
		t.Fatalf("formatted preview leaks its bytes: %q", got)
	}
}

func TestLoadAttachmentPreviewRefusesBeforeFetching(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		att  func(t *testing.T) domainmail.Attachment
		want error
	}{
		{
			name: "pdf is never previewed",
			att: func(t *testing.T) domainmail.Attachment {
				return makeAttachment(t, "att-1", "plan.pdf", "application/pdf", domainshared.Some(int64(10)), domainmail.AttachmentKindFile)
			},
			want: appmail.ErrAttachmentNotPreviewable,
		},
		{
			name: "dangerous declared type",
			att: func(t *testing.T) domainmail.Attachment {
				return makeAttachment(t, "att-1", "chart.png", "text/html", domainshared.Some(int64(10)), domainmail.AttachmentKindFile)
			},
			want: appmail.ErrAttachmentNotPreviewable,
		},
		{
			name: "declared size over the kind's cap",
			att: func(t *testing.T) domainmail.Attachment {
				size := domainmail.PreviewText.MaxBytes() + 1
				return makeAttachment(t, "att-1", "server.log", "text/plain", domainshared.Some(size), domainmail.AttachmentKindFile)
			},
			want: domainmail.ErrAttachmentPreviewTooLarge,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			wf, provider, _, _, folder := newAttachmentWorkflowFixture(t)
			provider.AttachmentBytesByID = map[string][]byte{"att-1": []byte("data")}

			preview, err := wf.LoadAttachmentPreview(context.Background(), folder, applicationtest.MessageID("msg-1"), tt.att(t))
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if preview.Bytes() != nil {
				t.Fatal("a refused preview carries bytes")
			}
			if calls := provider.Calls(); len(calls) != 0 {
				t.Fatalf("provider calls = %v, want none", calls)
			}
		})
	}
}

func TestLoadAttachmentPreviewDropsBytesThatFailTheCheck(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		file string
		size domainshared.Option[int64]
		data []byte
		want error
	}{
		{"html named png", "chart.png", domainshared.Some(int64(15)), []byte("<html>hi</html>"), domainmail.ErrAttachmentPreviewMismatch},
		{"binary named txt", "notes.txt", domainshared.None[int64](), []byte{0x7f, 'E', 'L', 'F', 0}, domainmail.ErrAttachmentPreviewMismatch},
		{"undeclared size over the cap", "notes.md", domainshared.None[int64](), bytes.Repeat([]byte("a"), int(domainmail.PreviewMarkdown.MaxBytes())+1), domainmail.ErrAttachmentPreviewTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			wf, provider, _, _, folder := newAttachmentWorkflowFixture(t)
			provider.AttachmentBytesByID = map[string][]byte{"att-1": tt.data}
			att := makeAttachment(t, "att-1", tt.file, "", tt.size, domainmail.AttachmentKindFile)

			preview, err := wf.LoadAttachmentPreview(context.Background(), folder, applicationtest.MessageID("msg-1"), att)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if preview.Bytes() != nil || preview.Kind() != domainmail.PreviewNone {
				t.Fatal("a failed preview carries bytes")
			}
		})
	}
}

func TestLoadAttachmentPreviewPassesDownloadErrorsOn(t *testing.T) {
	t.Parallel()
	wf, provider, _, _, folder := newAttachmentWorkflowFixture(t)
	att := makeAttachment(t, "att-1", "notes.txt", "text/plain", domainshared.None[int64](), domainmail.AttachmentKindFile)
	provider.AttachmentBytesByID = map[string][]byte{}

	if _, err := wf.LoadAttachmentPreview(context.Background(), folder, applicationtest.MessageID("msg-1"), att); !errors.Is(err, appmail.ErrAttachmentNotFound) {
		t.Fatalf("err = %v, want ErrAttachmentNotFound", err)
	}
}
