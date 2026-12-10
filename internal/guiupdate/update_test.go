package guiupdate

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

type updateDownloads struct {
	archive   []byte
	checksums []byte
	requests  []string
}

func (d *updateDownloads) RoundTrip(r *http.Request) (*http.Response, error) {
	d.requests = append(d.requests, r.URL.String())
	body := d.archive
	if strings.HasSuffix(r.URL.Path, "/SHA256SUMS") {
		body = d.checksums
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(string(body))),
		Request:    r,
	}, nil
}

type fakeLinuxPlatform struct {
	downloadDir string
	opened      []string
	openErr     error
}

func (p *fakeLinuxPlatform) DownloadDir() (string, error) { return p.downloadDir, nil }

func (p *fakeLinuxPlatform) OpenPackage(_ context.Context, path string) error {
	p.opened = append(p.opened, path)
	return p.openErr
}

func updateRelease(format, arch string) Release {
	tag := "v1.3.0"
	base := "https://github.com/Adyen/agent-marketplace/releases/download/" + tag + "/"
	var asset string
	switch format {
	case "macos-app":
		asset = "agent-marketplace-gui-" + tag + "-macos-universal.zip"
	case "rpm", "deb":
		asset = "agent-marketplace-gui-" + tag + "-linux-" + arch + "." + format
	}
	return Release{
		Version:        tag,
		AssetURL:       base + asset,
		ChecksumsURL:   base + "SHA256SUMS",
		ReleasePageURL: "https://github.com/Adyen/agent-marketplace/releases/tag/" + tag,
		DMGURL:         base + "agent-marketplace-gui-" + tag + "-macos-universal.dmg",
	}
}

func waitUpdate(t *testing.T, service *Service) Status {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := service.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	return service.Status()
}

// spec: gui-shell/unverified-linux-package-is-not-opened
func TestLinuxUnverifiedPackageIsDeletedAndNeverOpened(t *testing.T) {
	dir := t.TempDir()
	archive := []byte("tampered-package")
	asset := fmt.Sprintf("agent-marketplace-gui-v1.3.0-linux-%s.deb", runtime.GOARCH)
	downloads := &updateDownloads{
		archive:   archive,
		checksums: []byte(strings.Repeat("0", 64) + "  " + asset + "\n"),
	}
	platform := &fakeLinuxPlatform{downloadDir: dir}
	service := New(Config{
		Format:       "deb",
		Architecture: runtime.GOARCH,
		Client:       &http.Client{Transport: downloads},
		Linux:        platform,
	})

	service.Start(updateRelease("deb", runtime.GOARCH))
	result := waitUpdate(t, service)
	if result.Phase != PhaseFailed {
		t.Fatalf("phase = %q, want failed", result.Phase)
	}
	if len(platform.opened) != 0 {
		t.Fatalf("opened = %v, want none", platform.opened)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("unverified download remains: %v", entries)
	}
}
