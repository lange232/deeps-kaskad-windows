package version

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestDownloadInstallerVerifiesFile(t *testing.T) {
	const installer = "test MSI"
	update := Update{
		Tag:           "v0.6.4",
		installerSize: int64(len(installer)),
		digest:        sha256.Sum256([]byte(installer)),
	}
	for _, tt := range []struct {
		name string
		body string
		ok   bool
	}{
		{"verified", installer, true},
		{"different hash", "fake MSI", false},
		{"long download with no content length", installer + " extra", false},
		{"short download", "MSI", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.(http.Flusher).Flush()
				fmt.Fprint(w, tt.body)
			}))
			defer server.Close()
			directory := t.TempDir()
			path, err := downloadInstaller(t.Context(), server.Client(), server.URL, directory, update)
			if (err == nil) != tt.ok {
				t.Fatalf("path = %q, error = %v", path, err)
			}
			if tt.ok {
				data, err := os.ReadFile(path)
				if err != nil || string(data) != installer {
					t.Fatalf("downloaded %q, error = %v", data, err)
				}
			} else if files, err := os.ReadDir(directory); err != nil || len(files) != 0 {
				t.Fatalf("failed download left temporary files %v, error = %v", files, err)
			}
		})
	}
}
