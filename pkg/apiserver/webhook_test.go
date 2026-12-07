package apiserver

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/kbats183/simple-rtmp-restreamer/pkg/registry"
)

//nolint:paralleltest // The registry persists in the current working directory.
func TestStreamWebhookSettings(t *testing.T) {
	t.Chdir(t.TempDir())
	const receiverURL = "https://bot.example.org/hooks/restreamer/test"
	reg := registry.NewRegistry()
	routes := chi.NewRouter()
	newStreamsRouter(routes, reg).Routes()
	request := func(method, path, body string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		if w.Code != want {
			t.Fatalf("%s %s returned %d: %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	const streamPath = "/api/streams/lecture"
	const hookPath = streamPath + "/webhooks"
	const create = `{"name":"lecture"}`
	request(http.MethodPost, "/api/streams", create, http.StatusOK)
	request(http.MethodPut, hookPath, `["`+receiverURL+`"]`, http.StatusNoContent)
	request(http.MethodPut, hookPath, `["file:///invalid"]`, http.StatusBadRequest)
	request(http.MethodPost, "/api/streams", create, http.StatusOK)
	if strings.Contains(request(http.MethodGet, "/api/streams/-/status", "", http.StatusOK), receiverURL) {
		t.Fatal("status disclosed webhook")
	}
	reloaded := registry.NewRegistry()
	stream, err := reloaded.GetInternalStream("lecture")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Quit()
	if !slices.Equal(stream.WebhookURLs(), []string{receiverURL}) {
		t.Fatal("webhook not persisted")
	}
	request(http.MethodPut, hookPath, "[]", http.StatusNoContent)
	if strings.Contains(request(http.MethodGet, streamPath, "", http.StatusOK), receiverURL) {
		t.Fatal("webhook still present")
	}
	if err := reg.DeleteStream("lecture"); err != nil {
		t.Fatal(err)
	}
}
