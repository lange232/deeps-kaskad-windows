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
	// Long enough for slow links: the UI shows progress and the download
	// can be cancelled, so hanging until the user gives up is worse than
	// waiting.
	Timeout: 10 * time.Minute,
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

// DownloadInstallerProgress downloads the official MSI only if the confirmed
// version is still the latest stable update and GitHub provides its SHA-256
// digest. It reports downloaded and expected bytes through report, which may
// be nil. The caller owns the returned temporary file.
func DownloadInstallerProgress(ctx context.Context, tag string, report func(downloaded, total int64)) (string, error) {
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
	return downloadInstallerProgress(ctx, installerClient, UpdateURL(tag, true), "", update, report)
}

// progressCounter counts downloaded bytes. It never fails a write so the
// surrounding MultiWriter keeps working.
type progressCounter struct {
	done   int64
	total  int64
	report func(downloaded, total int64)
}

func (c *progressCounter) Write(p []byte) (int, error) {
	c.done += int64(len(p))
	if c.report != nil {
		c.report(c.done, c.total)
	}
	return len(p), nil
}

func downloadInstaller(ctx context.Context, client *http.Client, source, directory string, update Update) (string, error) {
	return downloadInstallerProgress(ctx, client, source, directory, update, nil)
}

func downloadInstallerProgress(ctx context.Context, client *http.Client, source, directory string, update Update, report func(downloaded, total int64)) (string, error) {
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
	counter := &progressCounter{total: update.installerSize, report: report}
	n, copyErr := io.Copy(io.MultiWriter(file, digest, counter), io.LimitReader(response.Body, update.installerSize+1))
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
