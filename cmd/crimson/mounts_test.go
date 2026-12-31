package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/crimson"
	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/server"
	"github.com/apv022/crimson/internal/workspace"
)

// The interactive services are offered to the owner alone.
func TestMountsAreForTheOwner(t *testing.T) {
	w, err := workspace.Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	core := actions.New(w, "test")
	defer core.Close(context.Background())
	agent, err := w.NewToken("helper")
	if err != nil {
		t.Fatal(err)
	}
	list, _, closeMounts := mounts(core)
	defer closeMounts()
	h := server.New(server.Options{Core: core, Web: crimson.Web(), Auth: server.NewLocal("owner-secret", []string{"localhost"}, w.AgentFor), Mounts: list})
	for path, owner := range map[string]int{"terminal/open": 404, "terminal/x/input": 404, "lsp/open": 400, "lsp/x/send": 404} {
		for token, want := range map[string]int{"": http.StatusUnauthorized, agent: http.StatusForbidden, "owner-secret": owner} {
			r := httptest.NewRequest("POST", "http://localhost/api/v1/"+path, strings.NewReader(`{"project":"none"}`))
			r.RemoteAddr = "127.0.0.1:1"
			if token != "" {
				r.Header.Set("Authorization", "Bearer "+token)
			}
			res := httptest.NewRecorder()
			h.ServeHTTP(res, r)
			if res.Code != want {
				t.Errorf("%s: %d, not %d: %s", path, res.Code, want, res.Body)
			}
		}
	}
}
