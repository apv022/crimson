// Package webio has the few HTTP helpers shared by the interactive services
// (terminal and language servers): JSON in and out in the API's error format,
// and server-sent events.
package webio

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/server"
)

// Error answers with the API's error format.
func Error(w http.ResponseWriter, err error) {
	code := actions.Code(err)
	reply(w, server.Status(code), map[string]any{"error": map[string]string{"code": code, "message": err.Error()}})
}

// JSON answers 200 with v.
func JSON(w http.ResponseWriter, v any) { reply(w, http.StatusOK, v) }

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Body reads a JSON request body of at most limit bytes. JSON is the only
// accepted type because a web page elsewhere cannot send it unasked.
func Body(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	if ct := r.Header.Get("Content-Type"); ct != "" {
		if mt, _, _ := mime.ParseMediaType(ct); mt != "application/json" {
			return nil, actions.Errorf("bad_request", "send application/json")
		}
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		return nil, actions.Errorf("bad_request", "the request is too large")
	}
	return b, nil
}

// Decode reads a JSON body into v.
func Decode(w http.ResponseWriter, r *http.Request, limit int64, v any) error {
	b, err := Body(w, r, limit)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return actions.Errorf("bad_request", "the body is not valid JSON")
	}
	return nil
}

// NewID returns an unguessable session id.
func NewID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Events is one server-sent event stream.
type Events struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

// Stream starts an event stream.
func Stream(w http.ResponseWriter) *Events {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	e := &Events{w: w, rc: http.NewResponseController(w)}
	_ = e.rc.SetWriteDeadline(time.Time{})
	fmt.Fprint(w, "retry: 1000\n\n")
	_ = e.rc.Flush()
	return e
}

// Send writes one event. data must not contain line breaks.
func (e *Events) Send(id uint64, event string, data []byte) error {
	_, err := fmt.Fprintf(e.w, "id: %d\nevent: %s\ndata: %s\n\n", id, event, data)
	return err
}

// Ping keeps proxies from closing a quiet stream.
func (e *Events) Ping() error {
	if _, err := fmt.Fprint(e.w, ": ping\n\n"); err != nil {
		return err
	}
	return e.Flush()
}

// Flush sends what was written.
func (e *Events) Flush() error { return e.rc.Flush() }
