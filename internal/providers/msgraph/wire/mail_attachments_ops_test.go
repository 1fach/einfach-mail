package wire_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

func newWireTestAPI(t *testing.T, handler http.HandlerFunc) (*wire.API, *auth.AccessToken, string, func()) {
	t.Helper()
	srv := httptest.NewServer(handler)
	u, err := url.Parse(srv.URL + "/v1.0/me")
	if err != nil {
		srv.Close()
		t.Fatalf("parse url: %v", err)
	}
	authority, err := transport.NewLoopbackAuthorityFromProfileEndpoint(u)
	if err != nil {
		srv.Close()
		t.Fatalf("authority: %v", err)
	}
	client := transport.NewClient(transport.ClientConfig{})
	tok, err := auth.NewAccessToken("test-token", time.Now(), time.Hour)
	if err != nil {
		srv.Close()
		t.Fatalf("token: %v", err)
	}
	return wire.NewAPI(authority, client), tok, srv.URL, srv.Close
}

func TestListAndDownloadMessageAttachments(t *testing.T) {
	t.Parallel()
	var baseURL string
	api, tok, srvURL, closeFn := newWireTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/messages/msg-1/attachments" && r.URL.Query().Get("page") == "":
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintf(w, `{
				"value": [
					{"@odata.type":"#microsoft.graph.fileAttachment","id":"att-1","name":"../report.pdf","contentType":"APPLICATION/PDF; name=x","size":123,"isInline":false},
					{"@odata.type":"#microsoft.graph.itemAttachment","id":"att-2","name":"nested.eml","contentType":"message/rfc822","size":45,"isInline":false}
				],
				"@odata.nextLink": "%s/v1.0/me/messages/msg-1/attachments?page=2"
			}`, baseURL)
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/messages/msg-1/attachments" && r.URL.Query().Get("page") == "2":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"value": [
					{"@odata.type":"#microsoft.graph.referenceAttachment","id":"att-3","name":"link","contentType":"text/plain","size":null,"isInline":true}
				]
			}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/messages/msg-1/attachments/att-1/$value":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("%PDF-1.7"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	baseURL = srvURL
	defer closeFn()

	list, err := api.ListMessageAttachments(context.Background(), mustMessageID(t, "msg-1"), tok)
	if err != nil {
		t.Fatalf("ListMessageAttachments: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("len(list) = %d, want 3", len(list))
	}
	if list[0].Name() != "report.pdf" || list[0].ContentType() != "application/pdf" || list[0].Kind() != mail.AttachmentKindFile {
		t.Fatalf("att 0 = name:%q ct:%q kind:%v", list[0].Name(), list[0].ContentType(), list[0].Kind())
	}
	if list[1].Kind() != mail.AttachmentKindItem {
		t.Fatalf("att 1 kind = %v, want Item", list[1].Kind())
	}
	if list[2].Kind() != mail.AttachmentKindReference || list[2].Size().IsSome() || !list[2].IsInline() {
		t.Fatalf("att 2 = kind:%v sizeSome:%v inline:%v", list[2].Kind(), list[2].Size().IsSome(), list[2].IsInline())
	}

	attID, _ := mail.NewAttachmentID("att-1")
	data, err := api.DownloadMessageAttachment(context.Background(), mustMessageID(t, "msg-1"), attID, tok)
	if err != nil || string(data) != "%PDF-1.7" {
		t.Fatalf("DownloadMessageAttachment = %q, %v", data, err)
	}
}

func TestListMessageAttachmentsCycleAndLimit(t *testing.T) {
	t.Parallel()
	var baseURL string
	api, tok, srvURL, closeFn := newWireTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0/me/messages/cycle/attachments":
			_, _ = fmt.Fprintf(w, `{"value":[],"@odata.nextLink":"%s/v1.0/me/messages/cycle/attachments"}`, baseURL)
		case "/v1.0/me/messages/many/attachments":
			items := make([]string, mail.MaxListedAttachments+1)
			for i := range items {
				items[i] = fmt.Sprintf(`{"@odata.type":"#microsoft.graph.fileAttachment","id":"a-%d","name":"f.txt","contentType":"text/plain","size":1}`, i)
			}
			_, _ = fmt.Fprintf(w, `{"value":[%s]}`, strings.Join(items, ","))
		}
	})
	baseURL = srvURL
	defer closeFn()

	if _, err := api.ListMessageAttachments(context.Background(), mustMessageID(t, "cycle"), tok); !errors.Is(err, transport.ErrInvalidResponse) {
		t.Fatalf("cycle err = %v, want ErrInvalidResponse", err)
	}
	if _, err := api.ListMessageAttachments(context.Background(), mustMessageID(t, "many"), tok); !errors.Is(err, transport.ErrPaginationLimitExceeded) {
		t.Fatalf("over limit err = %v, want ErrPaginationLimitExceeded", err)
	}
}

func TestSendMailSmallAndLargeAttachmentPathsAndCleanup(t *testing.T) {
	t.Parallel()
	rec, _ := mail.ParseRecipient("bob@example.test")
	subj, _ := mail.ParseSubject("Files")

	t.Run("no attachments keeps /me/sendMail", func(t *testing.T) {
		var path string
		api, tok, _, closeFn := newWireTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
			path = r.URL.Path
			w.WriteHeader(http.StatusAccepted)
		})
		defer closeFn()
		if err := api.SendMail(context.Background(), mail.NewDraft(rec, subj, "hi"), tok); err != nil {
			t.Fatalf("SendMail: %v", err)
		}
		if path != "/v1.0/me/sendMail" {
			t.Fatalf("path = %q, want /v1.0/me/sendMail", path)
		}
	})

	t.Run("small attachment (<3MB) uses POST /attachments then /send", func(t *testing.T) {
		var steps []string
		var gotContentBytes string
		api, tok, _, closeFn := newWireTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
			steps = append(steps, r.Method+" "+r.URL.Path)
			switch r.Method + " " + r.URL.Path {
			case "POST /v1.0/me/messages":
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"id":"tmp-draft-1"}`))
			case "POST /v1.0/me/messages/tmp-draft-1/attachments":
				var body struct {
					ODataType    string `json:"@odata.type"`
					Name         string `json:"name"`
					ContentBytes string `json:"contentBytes"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				gotContentBytes = body.ContentBytes
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"id":"att-1"}`))
			case "POST /v1.0/me/messages/tmp-draft-1/send":
				w.WriteHeader(http.StatusAccepted)
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		})
		defer closeFn()

		att, _ := mail.NewOutgoingAttachment("hello.txt", "text/plain", []byte("small-data"))
		draft, _ := mail.NewDraft(rec, subj, "body").WithAttachments([]mail.OutgoingAttachment{att})
		if err := api.SendMail(context.Background(), draft, tok); err != nil {
			t.Fatalf("SendMail small: %v", err)
		}
		wantSteps := []string{
			"POST /v1.0/me/messages",
			"POST /v1.0/me/messages/tmp-draft-1/attachments",
			"POST /v1.0/me/messages/tmp-draft-1/send",
		}
		if strings.Join(steps, ",") != strings.Join(wantSteps, ",") {
			t.Fatalf("steps = %v, want %v", steps, wantSteps)
		}
		if gotContentBytes != base64.StdEncoding.EncodeToString([]byte("small-data")) {
			t.Fatalf("contentBytes = %q", gotContentBytes)
		}
	})

	t.Run("large attachment (>=3MB) uses uploadSession + 320KiB-aligned chunks without Authorization", func(t *testing.T) {
		var mu sync.Mutex
		var ranges []string
		var sawAuthOnUpload bool
		var uploaded bytes.Buffer
		var sendCalls int
		var baseURL string

		api, tok, srvURL, closeFn := newWireTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			switch r.Method + " " + r.URL.Path {
			case "POST /v1.0/me/messages":
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"id":"tmp-draft-large"}`))
			case "POST /v1.0/me/messages/tmp-draft-large/attachments/createUploadSession":
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprintf(w, `{"uploadUrl":"%s/upload/session-1"}`, baseURL)
			case "PUT /upload/session-1":
				if r.Header.Get("Authorization") != "" {
					sawAuthOnUpload = true
				}
				ranges = append(ranges, r.Header.Get("Content-Range"))
				b, _ := io.ReadAll(r.Body)
				uploaded.Write(b)
				if len(ranges) == 1 {
					w.WriteHeader(http.StatusAccepted)
				} else {
					w.WriteHeader(http.StatusCreated)
				}
			case "POST /v1.0/me/messages/tmp-draft-large/send":
				sendCalls++
				w.WriteHeader(http.StatusAccepted)
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		})
		baseURL = srvURL
		defer closeFn()

		payload := bytes.Repeat([]byte("A"), int(mail.GraphUploadChunkBytes)+1234)
		att, _ := mail.NewOutgoingAttachment("big.pdf", "application/pdf", payload)
		draft, _ := mail.NewDraft(rec, subj, "body").WithAttachments([]mail.OutgoingAttachment{att})
		if err := api.SendMail(context.Background(), draft, tok); err != nil {
			t.Fatalf("SendMail large: %v", err)
		}
		if sawAuthOnUpload {
			t.Fatal("Authorization header leaked onto upload session PUT")
		}
		if len(ranges) != 2 {
			t.Fatalf("ranges = %v, want 2 chunks", ranges)
		}
		wantRange1 := fmt.Sprintf("bytes 0-%d/%d", mail.GraphUploadChunkBytes-1, len(payload))
		wantRange2 := fmt.Sprintf("bytes %d-%d/%d", mail.GraphUploadChunkBytes, len(payload)-1, len(payload))
		if ranges[0] != wantRange1 || ranges[1] != wantRange2 {
			t.Fatalf("ranges = %v, want [%s, %s]", ranges, wantRange1, wantRange2)
		}
		if !bytes.Equal(uploaded.Bytes(), payload) {
			t.Fatalf("uploaded len = %d, want %d", uploaded.Len(), len(payload))
		}
		if sendCalls != 1 {
			t.Fatalf("sendCalls = %d, want 1", sendCalls)
		}
	})

	t.Run("chunk failure cancels upload session and deletes temp draft without SendOutcomeUnknown", func(t *testing.T) {
		var deletedSession, deletedDraft, sentDraft, sawAuthOnDeleteSession bool
		var baseURL string

		api, tok, srvURL, closeFn := newWireTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.Method + " " + r.URL.Path {
			case "POST /v1.0/me/messages":
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"id":"tmp-draft-fail"}`))
			case "POST /v1.0/me/messages/tmp-draft-fail/attachments/createUploadSession":
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprintf(w, `{"uploadUrl":"%s/upload/session-fail"}`, baseURL)
			case "PUT /upload/session-fail":
				w.WriteHeader(http.StatusInternalServerError)
			case "DELETE /upload/session-fail":
				if r.Header.Get("Authorization") != "" {
					sawAuthOnDeleteSession = true
				}
				deletedSession = true
				w.WriteHeader(http.StatusNoContent)
			case "DELETE /v1.0/me/messages/tmp-draft-fail":
				deletedDraft = true
				w.WriteHeader(http.StatusNoContent)
			case "POST /v1.0/me/messages/tmp-draft-fail/send":
				sentDraft = true
				w.WriteHeader(http.StatusAccepted)
			}
		})
		baseURL = srvURL
		defer closeFn()

		payload := bytes.Repeat([]byte("B"), int(mail.GraphSimpleAttachmentLimitBytes))
		att, _ := mail.NewOutgoingAttachment("big.pdf", "application/pdf", payload)
		draft, _ := mail.NewDraft(rec, subj, "body").WithAttachments([]mail.OutgoingAttachment{att})
		err := api.SendMail(context.Background(), draft, tok)
		if !errors.Is(err, transport.ErrAttachmentUploadFailed) || errors.Is(err, transport.ErrSendOutcomeUnknown) {
			t.Fatalf("err = %v, want ErrAttachmentUploadFailed (not ErrSendOutcomeUnknown)", err)
		}
		if !deletedSession || !deletedDraft || sentDraft || sawAuthOnDeleteSession {
			t.Fatalf("cleanup state: delSession=%v delDraft=%v sent=%v authOnDel=%v", deletedSession, deletedDraft, sentDraft, sawAuthOnDeleteSession)
		}
	})

	t.Run("uncertain SendDraft returns ErrSendOutcomeUnknown and does not delete draft", func(t *testing.T) {
		var deletedDraft bool
		api, tok, _, closeFn := newWireTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.Method + " " + r.URL.Path {
			case "POST /v1.0/me/messages":
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"id":"tmp-draft-uncertain"}`))
			case "POST /v1.0/me/messages/tmp-draft-uncertain/attachments":
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"id":"att-1"}`))
			case "POST /v1.0/me/messages/tmp-draft-uncertain/send":
				w.WriteHeader(http.StatusInternalServerError)
			case "DELETE /v1.0/me/messages/tmp-draft-uncertain":
				deletedDraft = true
				w.WriteHeader(http.StatusNoContent)
			}
		})
		defer closeFn()

		att, _ := mail.NewOutgoingAttachment("a.txt", "text/plain", []byte("x"))
		draft, _ := mail.NewDraft(rec, subj, "body").WithAttachments([]mail.OutgoingAttachment{att})
		err := api.SendMail(context.Background(), draft, tok)
		if !errors.Is(err, transport.ErrSendOutcomeUnknown) {
			t.Fatalf("err = %v, want ErrSendOutcomeUnknown", err)
		}
		if deletedDraft {
			t.Fatal("temp draft must not be deleted after SendDraft was dispatched")
		}
	})

	t.Run("definite SendDraft rejection deletes the temp draft", func(t *testing.T) {
		for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden} {
			t.Run(http.StatusText(status), func(t *testing.T) {
				var mu sync.Mutex
				var sendCalls, deleteCalls int
				api, tok, _, closeFn := newWireTestAPI(t, func(w http.ResponseWriter, r *http.Request) {
					mu.Lock()
					defer mu.Unlock()
					switch r.Method + " " + r.URL.Path {
					case "POST /v1.0/me/messages":
						w.WriteHeader(http.StatusCreated)
						_, _ = w.Write([]byte(`{"id":"tmp-draft-rejected"}`))
					case "POST /v1.0/me/messages/tmp-draft-rejected/attachments":
						w.WriteHeader(http.StatusCreated)
						_, _ = w.Write([]byte(`{"id":"att-1"}`))
					case "POST /v1.0/me/messages/tmp-draft-rejected/send":
						sendCalls++
						w.WriteHeader(status)
					case "DELETE /v1.0/me/messages/tmp-draft-rejected":
						deleteCalls++
						w.WriteHeader(http.StatusNoContent)
					}
				})
				defer closeFn()

				att, _ := mail.NewOutgoingAttachment("a.txt", "text/plain", []byte("x"))
				draft, _ := mail.NewDraft(rec, subj, "body").WithAttachments([]mail.OutgoingAttachment{att})
				err := api.SendMail(context.Background(), draft, tok)
				if err == nil || errors.Is(err, transport.ErrSendOutcomeUnknown) {
					t.Fatalf("err = %v, want a definite rejection", err)
				}
				mu.Lock()
				defer mu.Unlock()
				if sendCalls != 1 {
					t.Fatalf("sendCalls = %d, want exactly 1 (no retry)", sendCalls)
				}
				if deleteCalls != 1 {
					t.Fatalf("deleteCalls = %d, want 1 temp draft cleanup", deleteCalls)
				}
			})
		}
	})

	_ = shared.Redacted
}
