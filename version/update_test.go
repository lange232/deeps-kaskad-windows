package version

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckUpdate(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		response    string
		wantTag     string
		wantMSI     bool
		wantFailure bool
	}{
		{"newer version with MSI", 200, `{"tag_name":"v0.6.10","body":"Changes","assets":[{"name":"deeps-kaskad-0.6.10-x64.msi","state":"uploaded"}]}`, "v0.6.10", true, false},
		{"already current", 200, `{"tag_name":"v0.6.3"}`, "", false, false},
		{"older release", 200, `{"tag_name":"v0.6.2"}`, "", false, false},
		{"draft", 200, `{"tag_name":"v0.6.4","draft":true}`, "", false, false},
		{"prerelease", 200, `{"tag_name":"v0.6.4","prerelease":true}`, "", false, false},
		{"prerelease tag", 200, `{"tag_name":"v0.6.4-rc.1"}`, "", false, false},
		{"MSI upload pending", 200, `{"tag_name":"v0.6.4","assets":[{"name":"deeps-kaskad-0.6.4-x64.msi","state":"new"}]}`, "v0.6.4", false, false},
		{"no x64 MSI", 200, `{"tag_name":"v0.6.4","assets":[{"name":"deeps-kaskad-0.6.4-arm64.msi","state":"uploaded"}]}`, "v0.6.4", false, false},
		{"malformed version", 200, `{"tag_name":"invalid"}`, "", false, true},
		{"GitHub unavailable", 503, `{}`, "", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.Header.Get("Accept") != "application/vnd.github+json" {
					t.Errorf("unexpected GitHub request: %s %v", r.Method, r.Header)
				}
				w.WriteHeader(tt.status)
				fmt.Fprint(w, tt.response)
			}))
			defer server.Close()
			update, err := checkUpdate(t.Context(), server.Client(), server.URL, "v0.6.3")
			if (err != nil) != tt.wantFailure || update.Tag != tt.wantTag || update.HasInstaller != tt.wantMSI {
				t.Fatalf("update = %+v, error = %v", update, err)
			}
		})
	}
}

func TestCheckUpdateDevToStable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"tag_name":"v0.8.0","assets":[{"name":"deeps-kaskad-0.8.0-x64.msi","state":"uploaded"}]}`)
	}))
	defer server.Close()
	update, err := checkUpdate(t.Context(), server.Client(), server.URL, "v0.8.0-dev.1")
	if err != nil || update.Tag != "v0.8.0" || !update.HasInstaller {
		t.Fatalf("update = %+v, error = %v", update, err)
	}
}

func TestUpdateURL(t *testing.T) {
	if got := UpdateURL("v0.6.4", true); got != releasesURL+"/download/v0.6.4/deeps-kaskad-0.6.4-x64.msi" {
		t.Fatalf("installer URL = %q", got)
	}
	if got := UpdateURL("v0.6.4", false); got != releasesURL+"/tag/v0.6.4" {
		t.Fatalf("release URL = %q", got)
	}
	for _, tag := range []string{"", "v0.6", "v0.6.4-rc.1", "v0.6.4/../../other", "https://example.test/x"} {
		if got := UpdateURL(tag, true); got != "" {
			t.Errorf("accepted %q: %q", tag, got)
		}
	}
}

func TestInstallerMetadataRequiresSHA256(t *testing.T) {
	const hash = "7fafee8271e441533eaebc2df0e9e7ea7b0ce208fd4ce7739474606eea9e6ae1"
	for _, tt := range []struct {
		name   string
		digest string
		size   int64
		ok     bool
	}{
		{"verified metadata", "sha256:" + hash, 7552512, true},
		{"missing digest", "", 7552512, false},
		{"short digest", "sha256:0123", 7552512, false},
		{"unknown size", "sha256:" + hash, 0, false},
		{"oversized package", "sha256:" + hash, maxInstallerSize + 1, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprintf(w, `{"tag_name":"v0.6.4","assets":[{"name":"deeps-kaskad-0.6.4-x64.msi","state":"uploaded","size":%d,"digest":%q}]}`, tt.size, tt.digest)
			}))
			defer server.Close()
			update, err := checkUpdate(t.Context(), server.Client(), server.URL, "v0.6.3")
			if err != nil || !update.HasInstaller || update.CanInstall != tt.ok {
				t.Fatalf("update = %+v, error = %v", update, err)
			}
		})
	}
}
