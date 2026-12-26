package wire_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"sync"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/transport"
)

type requestLog struct {
	mu    sync.Mutex
	steps []string
	body  map[string]string
}

func (l *requestLog) add(r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	l.mu.Lock()
	defer l.mu.Unlock()
	step := r.Method + " " + r.URL.Path
	l.steps = append(l.steps, step)
	if l.body == nil {
		l.body = map[string]string{}
	}
	l.body[step] = string(raw)
}

func (l *requestLog) list() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.steps)
}

func replySourceFixture(t *testing.T) mail.ReplySource {
	t.Helper()
	account := mustAccountID(t, "acc-1")
	message, err := shared.NewMessageID("source-1")
	if err != nil {
		t.Fatal(err)
	}
	return mail.NewReplySource(mail.NewFolderReference(account, mustFolderID(t, "inbox")), message)
}

func filesFixture(t *testing.T, names ...string) []mail.OutgoingAttachment {
	t.Helper()
	var out []mail.OutgoingAttachment
	for _, name := range names {
		att, err := mail.NewOutgoingAttachment(name, "text/plain", []byte("synthetic "+name))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, att)
	}
	return out
}

func TestAPI_ReplyWithoutFilesKeepsTheSingleReplyRequest(t *testing.T) {
	t.Parallel()
	var log requestLog
	api, tok, _, closeFn := newWireTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
		log.add(r)
		w.WriteHeader(http.StatusAccepted)
	})
	defer closeFn()
	draft := mail.NewReplyDraft(replySourceFixture(t), "thanks")
	if err := api.ReplyToMessage(context.Background(), draft, tok); err != nil {
		t.Fatalf("ReplyToMessage: %v", err)
	}
	if got, want := log.list(), []string{"POST /v1.0/me/messages/source-1/reply"}; !slices.Equal(got, want) {
		t.Fatalf("steps = %v, want %v", got, want)
	}
}

func TestAPI_ReplyWithFilesUsesACreateReplyDraftAndOneSend(t *testing.T) {
	t.Parallel()
	var log requestLog
	api, tok, _, closeFn := newWireTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
		log.add(r)
		switch r.Method + " " + r.URL.Path {
		case "POST /v1.0/me/messages/source-1/createReply":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"reply-draft-1"}`))
		case "POST /v1.0/me/messages/reply-draft-1/attachments":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"att"}`))
		case "POST /v1.0/me/messages/reply-draft-1/send":
			w.WriteHeader(http.StatusAccepted)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	defer closeFn()
	draft, err := mail.NewReplyDraft(replySourceFixture(t), "thanks").WithAttachments(filesFixture(t, "a.txt", "b.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := api.ReplyToMessage(context.Background(), draft, tok); err != nil {
		t.Fatalf("ReplyToMessage: %v", err)
	}
	want := []string{
		"POST /v1.0/me/messages/source-1/createReply",
		"POST /v1.0/me/messages/reply-draft-1/attachments",
		"POST /v1.0/me/messages/reply-draft-1/attachments",
		"POST /v1.0/me/messages/reply-draft-1/send",
	}
	if got := log.list(); !slices.Equal(got, want) {
		t.Fatalf("steps = %v, want %v", got, want)
	}
	var created struct {
		Message struct {
			Body struct {
				Content string `json:"content"`
			} `json:"body"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(log.body["POST /v1.0/me/messages/source-1/createReply"]), &created); err != nil || created.Message.Body.Content != "thanks" {
		t.Fatalf("createReply body = %q (%v)", log.body["POST /v1.0/me/messages/source-1/createReply"], err)
	}
}

func TestAPI_ReplyWithFilesFailureBeforeSendDeletesTheDraftAndNeverSends(t *testing.T) {
	t.Parallel()
	var log requestLog
	api, tok, _, closeFn := newWireTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
		log.add(r)
		switch r.Method + " " + r.URL.Path {
		case "POST /v1.0/me/messages/source-1/createReply":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"reply-draft-2"}`))
		case "POST /v1.0/me/messages/reply-draft-2/attachments":
			w.WriteHeader(http.StatusInternalServerError)
		case "DELETE /v1.0/me/messages/reply-draft-2":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	defer closeFn()
	draft, err := mail.NewReplyDraft(replySourceFixture(t), "thanks").WithAttachments(filesFixture(t, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	err = api.ReplyToMessage(context.Background(), draft, tok)
	if !errors.Is(err, transport.ErrAttachmentUploadFailed) || errors.Is(err, transport.ErrSendOutcomeUnknown) {
		t.Fatalf("err = %v, want ErrAttachmentUploadFailed and not an unknown outcome", err)
	}
	steps := log.list()
	if slices.Contains(steps, "POST /v1.0/me/messages/reply-draft-2/send") {
		t.Fatalf("a failed upload must not send, steps = %v", steps)
	}
	if !slices.Contains(steps, "DELETE /v1.0/me/messages/reply-draft-2") {
		t.Fatalf("the temporary draft must be deleted, steps = %v", steps)
	}
}

func TestAPI_ReplyWithFilesUncertainSendKeepsTheDraft(t *testing.T) {
	t.Parallel()
	var log requestLog
	api, tok, _, closeFn := newWireTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
		log.add(r)
		switch r.Method + " " + r.URL.Path {
		case "POST /v1.0/me/messages/source-1/createReply":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"reply-draft-3"}`))
		case "POST /v1.0/me/messages/reply-draft-3/attachments":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"att"}`))
		case "POST /v1.0/me/messages/reply-draft-3/send":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	defer closeFn()
	draft, err := mail.NewReplyDraft(replySourceFixture(t), "thanks").WithAttachments(filesFixture(t, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	err = api.ReplyToMessage(context.Background(), draft, tok)
	if !errors.Is(err, transport.ErrSendOutcomeUnknown) {
		t.Fatalf("err = %v, want ErrSendOutcomeUnknown", err)
	}
	if slices.Contains(log.list(), "DELETE /v1.0/me/messages/reply-draft-3") {
		t.Fatal("an uncertain send must keep the draft as evidence")
	}
}

func TestAPI_AttachFilesToDraftUploadsEachFileOnceAndStopsAtTheFirstFailure(t *testing.T) {
	t.Parallel()
	draftID, _ := shared.NewMessageID("draft-9")
	t.Run("uploads in order and never sends", func(t *testing.T) {
		t.Parallel()
		var log requestLog
		api, tok, _, closeFn := newWireTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
			log.add(r)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"att"}`))
		})
		defer closeFn()
		if err := api.AttachFilesToDraft(context.Background(), draftID, filesFixture(t, "a.txt", "b.txt"), tok); err != nil {
			t.Fatalf("AttachFilesToDraft: %v", err)
		}
		want := []string{"POST /v1.0/me/messages/draft-9/attachments", "POST /v1.0/me/messages/draft-9/attachments"}
		if got := log.list(); !slices.Equal(got, want) {
			t.Fatalf("steps = %v, want %v", got, want)
		}
	})
	t.Run("a failed upload stops the rest and leaves the draft", func(t *testing.T) {
		t.Parallel()
		var log requestLog
		api, tok, _, closeFn := newWireTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
			log.add(r)
			w.WriteHeader(http.StatusInternalServerError)
		})
		defer closeFn()
		err := api.AttachFilesToDraft(context.Background(), draftID, filesFixture(t, "a.txt", "b.txt"), tok)
		if !errors.Is(err, transport.ErrAttachmentUploadFailed) {
			t.Fatalf("err = %v, want ErrAttachmentUploadFailed", err)
		}
		if got := log.list(); len(got) != 1 {
			t.Fatalf("steps = %v, want exactly one upload and no retry", got)
		}
	})
	t.Run("files over the limits are refused before a request", func(t *testing.T) {
		t.Parallel()
		var log requestLog
		api, tok, _, closeFn := newWireTestAPI(t, func(w http.ResponseWriter, r *http.Request) { log.add(r) })
		defer closeFn()
		many := make([]mail.OutgoingAttachment, 0, mail.MaxOutgoingAttachments+1)
		for range mail.MaxOutgoingAttachments + 1 {
			many = append(many, filesFixture(t, "a.txt")...)
		}
		if err := api.AttachFilesToDraft(context.Background(), draftID, many, tok); err == nil {
			t.Fatal("too many files must be refused")
		}
		if got := log.list(); len(got) != 0 {
			t.Fatalf("steps = %v, want no request", got)
		}
	})
}
