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

func TestDevReleaseTag(t *testing.T) {
	for _, tag := range []string{
		"v0.8.0-dev.1", "v0.8.0-dev.2", "v0.8.0-dev.10", "v1.2.3-dev.98",
	} {
		if !devReleaseTag(tag) {
			t.Errorf("rejected valid dev tag %q", tag)
		}
	}
	for _, tag := range []string{
		"", "v0.8.0", "v0.8.0-rc.1", "v0.8.0-dev.0", "v0.8.0-dev.99",
		"v0.8.0-dev.01", "v0.8.0-dev.001", "v0.8.0-dev.2.1",
		"v0.8.0-dev.2+meta", "0.8.0-dev.2", "v0.8-dev.2", "invalid",
	} {
		if devReleaseTag(tag) {
			t.Errorf("accepted invalid dev tag %q", tag)
		}
	}
}

func TestCheckUpdateForChannel(t *testing.T) {
	hits := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits[r.URL.Path]++
		switch r.URL.Path {
		case "/latest":
			fmt.Fprint(w, `{"tag_name":"v0.8.0","prerelease":false}`)
		case "/list":
			fmt.Fprint(w, `[{"tag_name":"v0.8.0-dev.3","prerelease":true}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	stable, err := checkUpdateFor(t.Context(), server.Client(), "v0.7.1", server.URL+"/latest", server.URL+"/list")
	if err != nil || stable.Tag != "v0.8.0" {
		t.Fatalf("stable update = %+v, err = %v", stable, err)
	}
	if hits["/latest"] != 1 || hits["/list"] != 0 {
		t.Fatalf("stable channel hits = %v", hits)
	}

	dev, err := checkUpdateFor(t.Context(), server.Client(), "v0.8.0-dev.2", server.URL+"/latest", server.URL+"/list")
	if err != nil || dev.Tag != "v0.8.0-dev.3" {
		t.Fatalf("dev update = %+v, err = %v", dev, err)
	}
	if hits["/list"] != 1 {
		t.Fatalf("dev channel hits = %v", hits)
	}
}

func TestCheckDevUpdate(t *testing.T) {
	tests := []struct {
		name       string
		currentTag string
		status     int
		response   string
		wantTag    string
		wantErr    bool
	}{
		{
			"unordered list picks highest",
			"v0.8.0-dev.9", 200,
			`[{"tag_name":"v0.8.0-dev.8","prerelease":true},{"tag_name":"v0.8.0-dev.10","prerelease":true},{"tag_name":"v0.8.0-dev.9","prerelease":true}]`,
			"v0.8.0-dev.10", false,
		},
		{
			"newer dev with asset",
			"v0.8.0-dev.1", 200,
			`[{"tag_name":"v0.7.1","prerelease":false},{"tag_name":"v0.8.0-dev.2","prerelease":true}]`,
			"v0.8.0-dev.2", false,
		},
		{
			"draft ignored",
			"v0.8.0-dev.1", 200,
			`[{"tag_name":"v0.8.0-dev.2","prerelease":true,"draft":true}]`,
			"", false,
		},
		{
			"mismatched pre-release flags ignored",
			"v0.8.0-dev.1", 200,
			`[{"tag_name":"v0.8.0-dev.2","prerelease":false},{"tag_name":"v0.8.0","prerelease":true}]`,
			"", false,
		},
		{
			"rc and invalid dev numbers ignored",
			"v0.8.0-dev.1", 200,
			`[{"tag_name":"v0.8.0-rc.1","prerelease":true},{"tag_name":"v0.8.0-dev.0","prerelease":true},{"tag_name":"v0.8.0-dev.99","prerelease":true},{"tag_name":"v0.8.0-dev.01","prerelease":true}]`,
			"", false,
		},
		{
			"broken tags ignored beside valid",
			"v0.8.0-dev.1", 200,
			`[{"tag_name":"invalid","prerelease":true},{"tag_name":"v0.8.0+build","prerelease":false},{"tag_name":"v0.8.0-dev.2+meta","prerelease":true},{"tag_name":"v0.8.0-dev.3","prerelease":true}]`,
			"v0.8.0-dev.3", false,
		},
		{
			"non-200 response",
			"v0.8.0-dev.2", 500, `{}`, "", true,
		},
		{
			"next dev base accepted",
			"v0.8.0-dev.2", 200,
			`[{"tag_name":"v0.8.0-dev.5","prerelease":true},{"tag_name":"v0.9.0-dev.1","prerelease":true}]`,
			"v0.9.0-dev.1", false,
		},
		{
			"stable same base beats dev",
			"v0.8.0-dev.2", 200,
			`[{"tag_name":"v0.8.0","prerelease":false},{"tag_name":"v0.8.0-dev.5","prerelease":true}]`,
			"v0.8.0", false,
		},
		{
			"older releases ignored",
			"v0.8.0-dev.2", 200,
			`[{"tag_name":"v0.7.1","prerelease":false},{"tag_name":"v0.8.0-dev.1","prerelease":true}]`,
			"", false,
		},
		{
			"malformed response",
			"v0.8.0-dev.1", 200, `{not json`, "", true,
		},
		{
			"GitHub unavailable",
			"v0.8.0-dev.1", 503, `{}`, "", true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				fmt.Fprint(w, tt.response)
			}))
			defer server.Close()
			update, err := checkDevUpdate(t.Context(), server.Client(), server.URL, tt.currentTag)
			if (err != nil) != tt.wantErr || update.Tag != tt.wantTag {
				t.Fatalf("update = %+v, error = %v", update, err)
			}
		})
	}
}

func TestDevUpdateInstallerDigest(t *testing.T) {
	const hash = "7fafee8271e441533eaebc2df0e9e7ea7b0ce208fd4ce7739474606eea9e6ae1"
	for _, tt := range []struct {
		name   string
		digest string
		ok     bool
	}{
		{"verified metadata", "sha256:" + hash, true},
		{"missing digest", "", false},
		{"malformed digest", "sha256:0123", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprintf(w, `[{"tag_name":"v0.8.0-dev.2","prerelease":true,"assets":[{"name":"deeps-kaskad-0.8.0-dev.2-x64.msi","state":"uploaded","size":123,"digest":%q}]}]`, tt.digest)
			}))
			defer server.Close()
			update, err := checkDevUpdate(t.Context(), server.Client(), server.URL, "v0.8.0-dev.1")
			if err != nil || update.Tag != "v0.8.0-dev.2" || !update.HasInstaller || update.CanInstall != tt.ok {
				t.Fatalf("update = %+v, error = %v", update, err)
			}
		})
	}
}

func TestReleaseResponseLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "12345678901234567")
	}))
	defer server.Close()
	if _, err := fetchReleaseJSON(t.Context(), server.Client(), server.URL, 16); err == nil {
		t.Fatal("oversized response was accepted")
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
	if got := updateURL("v0.8.0-dev.2", true, "v0.8.0-dev.1"); got != releasesURL+"/download/v0.8.0-dev.2/deeps-kaskad-0.8.0-dev.2-x64.msi" {
		t.Fatalf("dev installer URL = %q", got)
	}
	if got := updateURL("v0.8.0-dev.2", false, "v0.8.0-dev.1"); got != releasesURL+"/tag/v0.8.0-dev.2" {
		t.Fatalf("dev release URL = %q", got)
	}
	if got := updateURL("v0.8.0-dev.2", true, "v0.7.1"); got != "" {
		t.Fatalf("stable client accepted dev URL %q", got)
	}
	for _, tag := range []string{
		"", "v0.6", "v0.6.4-rc.1", "v0.6.4/../../other", "https://example.test/x",
		"v0.8.0-dev.0", "v0.8.0-dev.99", "v0.8.0-dev.01", "v0.8.0-dev.2+meta",
	} {
		if got := updateURL(tag, true, "v0.8.0-dev.1"); got != "" {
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
