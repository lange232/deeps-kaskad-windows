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

// CheckUpdate checks only the latest stable release in the official repository.
func CheckUpdate(ctx context.Context) (Update, error) {
	return checkUpdate(ctx, releaseClient, latestReleaseAPI, "v"+Number)
}

func checkUpdate(ctx context.Context, client *http.Client, endpoint, currentTag string) (Update, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Update{}, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", HTTPProduct)
	response, err := client.Do(request)
	if err != nil {
		return Update{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Update{}, fmt.Errorf("GitHub release API returned HTTP %d", response.StatusCode)
	}

	var release struct {
		Tag        string `json:"tag_name"`
		Body       string `json:"body"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name   string `json:"name"`
			State  string `json:"state"`
			Size   int64  `json:"size"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 256<<10)).Decode(&release); err != nil {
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
	return result, nil
}

func stableReleaseTag(tag string) bool {
	return tag != "" && semver.Canonical(tag) == tag && semver.Prerelease(tag) == ""
}

func installerName(tag string) string {
	return "deeps-kaskad-" + strings.TrimPrefix(tag, "v") + "-x64.msi"
}

// UpdateURL constructs an official GitHub URL without trusting links from a response.
func UpdateURL(tag string, installer bool) string {
	if !stableReleaseTag(tag) {
		return ""
	}
	if installer {
		return releasesURL + "/download/" + tag + "/" + installerName(tag)
	}
	return releasesURL + "/tag/" + tag
}
