//go:build windows

package uiwails

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

// The embedded frontend must contain every resource referenced by the pages;
// opening the main, editor and About windows must not need external files.
func TestEmbeddedAssetsContainReferencedResources(t *testing.T) {
	index, err := fs.ReadFile(assets, "assets/index.html")
	if err != nil {
		t.Fatal(err)
	}
	resource := regexp.MustCompile(`(?:href|src)="([^"]+)"`)
	for _, match := range resource.FindAllStringSubmatch(string(index), -1) {
		path := match[1]
		if strings.HasPrefix(path, "/") || strings.Contains(path, ":") {
			continue
		}
		if _, err := fs.Stat(assets, "assets/"+path); err != nil {
			t.Errorf("index.html references missing embedded resource %q: %v", path, err)
		}
	}
	if strings.Contains(string(index), "<style>") {
		t.Error("index.html still contains an inline style block")
	}
	for _, file := range []string{
		"assets/index.html", "assets/about.html", "assets/theme.css",
		"assets/css/base.css", "assets/js/bootstrap.js", "assets/js/app.js",
		"assets/js/window_controls.js", "assets/fonts/inter-latin.woff2",
	} {
		if _, err := fs.Stat(assets, file); err != nil {
			t.Errorf("missing embedded asset %q: %v", file, err)
		}
	}
}

func TestAssetHandlerServesAllWindowEntryPoints(t *testing.T) {
	var api atomic.Value
	api.Store(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	handler := assetHandler(&api)
	for _, path := range []string{
		"/", "/?edit=test", "/about.html?language=ru", "/theme.css",
		"/css/base.css", "/css/dialogs.css", "/js/bootstrap.js", "/js/app.js",
		"/js/window_controls.js", "/api/state",
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK && recorder.Code != http.StatusNoContent {
			t.Errorf("GET %s = %d, want 200 or 204", path, recorder.Code)
		}
		if recorder.Body.Len() == 0 && !strings.HasPrefix(path, "/api/") {
			t.Errorf("GET %s returned an empty body", path)
		}
	}
}
