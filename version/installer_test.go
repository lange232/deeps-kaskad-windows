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

func TestDownloadInstallerReportsProgress(t *testing.T) {
	const installer = "test MSI"
	update := Update{
		Tag:           "v0.6.4",
		installerSize: int64(len(installer)),
		digest:        sha256.Sum256([]byte(installer)),
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.(http.Flusher).Flush()
		fmt.Fprint(w, installer)
	}))
	defer server.Close()
	var reports [][2]int64
	path, err := downloadInstallerProgress(t.Context(), server.Client(), server.URL, t.TempDir(), update,
		func(downloaded, total int64) {
			reports = append(reports, [2]int64{downloaded, total})
		})
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	defer os.Remove(path)
	if len(reports) == 0 {
		t.Fatal("no progress reported")
	}
	previous := int64(-1)
	for _, report := range reports {
		if report[0] <= previous {
			t.Fatalf("progress went backwards: %v", reports)
		}
		previous = report[0]
		if report[1] != int64(len(installer)) {
			t.Fatalf("total = %d, want %d", report[1], len(installer))
		}
	}
	if previous != int64(len(installer)) {
		t.Fatalf("final downloaded = %d, want %d", previous, len(installer))
	}
}
