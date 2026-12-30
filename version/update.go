package version

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const releaseRepository = "lange232/deeps-kaskad-windows"
const releasesURL = "https://github.com/" + releaseRepository + "/releases"
const latestReleaseAPI = "https://api.github.com/repos/" + releaseRepository + "/releases/latest"
const releasesListAPI = "https://api.github.com/repos/" + releaseRepository + "/releases?per_page=100"
const maxReleaseResponse = 256 << 10
const maxReleaseListResponse = 8 << 20
const maxInstallerSize = 128 << 20

var releaseClient = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type Update struct {
	Tag          string `json:"tag,omitempty"`
	Notes        string `json:"notes,omitempty"`
	HasInstaller bool   `json:"hasInstaller"`
	CanInstall   bool   `json:"canInstall"`

	installerSize int64
	digest        [sha256.Size]byte
}

type releaseAsset struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}

type releaseInfo struct {
	Tag        string         `json:"tag_name"`
	Body       string         `json:"body"`
	Draft      bool           `json:"draft"`
	Prerelease bool           `json:"prerelease"`
	Assets     []releaseAsset `json:"assets"`
}

// CheckUpdate checks the stable channel for stable clients and the release list
// for development clients.
func CheckUpdate(ctx context.Context) (Update, error) {
	return checkUpdateFor(ctx, releaseClient, "v"+Number, latestReleaseAPI, releasesListAPI)
}

func checkUpdateFor(ctx context.Context, client *http.Client, currentTag, stableEndpoint, listEndpoint string) (Update, error) {
	if devReleaseTag(currentTag) {
		return checkDevUpdate(ctx, client, listEndpoint, currentTag)
	}
	return checkUpdate(ctx, client, stableEndpoint, currentTag)
}

func fetchReleaseJSON(ctx context.Context, client *http.Client, endpoint string, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", HTTPProduct)
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub release API returned HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, errors.New("GitHub release API response exceeds limit")
	}
	return body, nil
}

func checkUpdate(ctx context.Context, client *http.Client, endpoint, currentTag string) (Update, error) {
	body, err := fetchReleaseJSON(ctx, client, endpoint, maxReleaseResponse)
	if err != nil {
		return Update{}, err
	}
	var release releaseInfo
	if err := json.Unmarshal(body, &release); err != nil {
		return Update{}, err
	}
	if release.Draft || release.Prerelease || semver.Prerelease(release.Tag) != "" {
		return Update{}, nil
	}
	if !stableReleaseTag(release.Tag) {
		return Update{}, errors.New("invalid GitHub release version")
	}
	if semver.Compare(release.Tag, currentTag) <= 0 {
		return Update{}, nil
	}
	return updateFromRelease(release), nil
}

func checkDevUpdate(ctx context.Context, client *http.Client, endpoint, currentTag string) (Update, error) {
	body, err := fetchReleaseJSON(ctx, client, endpoint, maxReleaseListResponse)
	if err != nil {
		return Update{}, err
	}
	var releases []releaseInfo
	if err := json.Unmarshal(body, &releases); err != nil {
		return Update{}, err
	}
	var selected *releaseInfo
	for i := range releases {
		release := &releases[i]
		if release.Draft {
			continue
		}
		stable := stableReleaseTag(release.Tag)
		dev := devReleaseTag(release.Tag)
		if !stable && !dev {
			continue
		}
		// A release's tag and GitHub pre-release flag must agree.
		if (stable && release.Prerelease) || (dev && !release.Prerelease) {
			continue
		}
		if semver.Compare(release.Tag, currentTag) <= 0 {
			continue
		}
		if selected == nil || semver.Compare(release.Tag, selected.Tag) > 0 {
			selected = release
		}
	}
	if selected == nil {
		return Update{}, nil
	}
	return updateFromRelease(*selected), nil
}

func updateFromRelease(release releaseInfo) Update {
	result := Update{Tag: release.Tag, Notes: strings.TrimSpace(release.Body)}
	for _, asset := range release.Assets {
		if asset.Name == installerName(release.Tag) && asset.State == "uploaded" {
			result.HasInstaller = true
			digestHex, hasSHA256 := strings.CutPrefix(asset.Digest, "sha256:")
			digest, err := hex.DecodeString(digestHex)
			if hasSHA256 && err == nil && len(digest) == sha256.Size &&
				asset.Size > 0 && asset.Size <= maxInstallerSize {
				result.CanInstall = true
				result.installerSize = asset.Size
				copy(result.digest[:], digest)
			}
			break
		}
	}
	return result
}

func stableReleaseTag(tag string) bool {
	return tag != "" && semver.Canonical(tag) == tag && semver.Prerelease(tag) == ""
}

// devReleaseTag accepts only canonical vX.Y.Z-dev.N tags with N from 1 to 98.
func devReleaseTag(tag string) bool {
	if tag == "" || semver.Canonical(tag) != tag {
		return false
	}
	rest, ok := strings.CutPrefix(semver.Prerelease(tag), "-dev.")
	if !ok || rest == "" || len(rest) > 2 || rest[0] == '0' {
		return false
	}
	n := 0
	for i := 0; i < len(rest); i++ {
		if rest[i] < '0' || rest[i] > '9' {
			return false
		}
		n = n*10 + int(rest[i]-'0')
	}
	return n >= 1 && n <= 98
}

func installerName(tag string) string {
	return "deeps-kaskad-" + strings.TrimPrefix(tag, "v") + "-x64.msi"
}

func updateURL(tag string, installer bool, currentTag string) string {
	stable := stableReleaseTag(tag)
	dev := devReleaseTag(currentTag) && devReleaseTag(tag)
	if !stable && !dev {
		return ""
	}
	if installer {
		return releasesURL + "/download/" + tag + "/" + installerName(tag)
	}
	return releasesURL + "/tag/" + tag
}

// UpdateURL constructs an official GitHub URL without trusting links from a response.
func UpdateURL(tag string, installer bool) string {
	return updateURL(tag, installer, "v"+Number)
}
