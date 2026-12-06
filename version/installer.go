package version

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

var (
	ErrReleaseChanged = errors.New("the latest release changed")
	ErrNoVerifiedMSI  = errors.New("there is no installer with a verified digest")
)

var installerClient = &http.Client{
	Timeout: 2 * time.Minute,
	CheckRedirect: func(request *http.Request, via []*http.Request) error {
		if len(via) >= 5 || request.URL.Scheme != "https" || request.URL.User != nil {
			return http.ErrUseLastResponse
		}
		switch request.URL.Host {
		case "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
			return nil
		default:
			return http.ErrUseLastResponse
		}
	},
}

// DownloadInstaller downloads the official MSI only if the confirmed version
// is still the latest stable update and GitHub provides its SHA-256 digest.
// The caller owns the returned temporary file.
func DownloadInstaller(ctx context.Context, tag string) (string, error) {
	update, err := CheckUpdate(ctx)
	if err != nil {
		return "", err
	}
	if tag == "" || tag != update.Tag {
		return "", ErrReleaseChanged
	}
	if !update.CanInstall {
		return "", ErrNoVerifiedMSI
	}
	return downloadInstaller(ctx, installerClient, UpdateURL(tag, true), "", update)
}

func downloadInstaller(ctx context.Context, client *http.Client, source, directory string, update Update) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("User-Agent", HTTPProduct)
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub installer download returned HTTP %d", response.StatusCode)
	}
	if response.ContentLength >= 0 && response.ContentLength != update.installerSize {
		return "", errors.New("installer size does not match the release")
	}

	file, err := os.CreateTemp(directory, "deeps-kaskad-"+update.Tag+"-*.msi")
	if err != nil {
		return "", err
	}
	path := file.Name()
	keep := false
	defer func() {
		if !keep {
			os.Remove(path)
		}
	}()
	digest := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(file, digest), io.LimitReader(response.Body, update.installerSize+1))
	closeErr := file.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		return "", err
	}
	if n != update.installerSize || [sha256.Size]byte(digest.Sum(nil)) != update.digest {
		return "", errors.New("installer size or SHA-256 does not match the release")
	}
	keep = true
	return path, nil
}
