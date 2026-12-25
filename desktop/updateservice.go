package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"openrouting/internal/changelog"
	"openrouting/internal/cli"
	"openrouting/internal/update"

	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

// updateBaseURL is set with -ldflags -X only for testing; empty uses GitHub.
var updateBaseURL string

type UpdateRelease struct{ Version, Date, Notes, URL string }

type FailedUpdate struct{ Version, Current, URL string }

type updateAttempt struct {
	Version string `json:"version"`
}

type UpdateStatus struct {
	Current    string
	Releases   []UpdateRelease
	CanInstall bool
	Blocked    string
}

type updateInstaller interface {
	Check(context.Context) (*updater.Release, error)
	DownloadAndInstall(context.Context) error
	Restart(context.Context) error
}

type UpdateService struct {
	check      func(context.Context, string) ([]update.Release, error)
	installer  updateInstaller
	busy       func() string
	blocked    func() string
	installMu  sync.Mutex
	attempt    string
	failedOnce sync.Once
	failed     *FailedUpdate
}

func (s *UpdateService) Check() (UpdateStatus, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	blocked := s.installBlocked()
	status := UpdateStatus{Current: cli.Version, Releases: []UpdateRelease{}, CanInstall: blocked == "", Blocked: blocked}
	releases, err := s.check(ctx, status.Current)
	if err != nil {
		return status, fmt.Errorf("could not check for updates: %w", err)
	}
	for _, r := range releases {
		status.Releases = append(status.Releases, UpdateRelease{r.Version, r.Published.Format(time.DateOnly), r.Notes, r.URL})
	}
	return status, nil
}

func (s *UpdateService) Changelog() []UpdateRelease {
	entries := changelog.Entries()
	releases := make([]UpdateRelease, 0, len(entries))
	for _, e := range entries {
		releases = append(releases, UpdateRelease{e.Version, e.Date, e.Notes, updateReleaseURL(e.Version)})
	}
	return releases
}

func updateReleaseURL(version string) string {
	return "https://github.com/" + update.Repository + "/releases/tag/v" + version
}

func (s *UpdateService) FailedUpdate() *FailedUpdate {
	s.failedOnce.Do(func() {
		if s.attempt == "" {
			return
		}
		data, err := os.ReadFile(s.attempt)
		_ = os.Remove(s.attempt)
		var attempt updateAttempt
		if err != nil || json.Unmarshal(data, &attempt) != nil {
			return
		}
		current := cli.Version
		if cmp, err := update.Compare(attempt.Version, current); err == nil && cmp > 0 {
			s.failed = &FailedUpdate{attempt.Version, current, updateReleaseURL(attempt.Version)}
		}
	})
	return s.failed
}

func (s *UpdateService) Install(version string) error {
	if !s.installMu.TryLock() {
		return errors.New("an update is already in progress")
	}
	defer s.installMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	if reason := s.installBlocked(); reason != "" {
		return errors.New(reason)
	}
	if reason := s.busy(); reason != "" {
		return errors.New(reason)
	}
	release, err := s.installer.Check(ctx)
	if err != nil {
		return fmt.Errorf("could not check for updates: %w", err)
	}
	if release == nil || release.Version != version {
		return errors.New("the requested update is no longer available; check again")
	}
	if v := release.Verification; v == nil || v.DigestAlgo != "sha256" || len(v.Digest) != sha256.Size {
		return errors.New("the update has no valid SHA-256 checksum; use the download page instead")
	}
	if err := s.installer.DownloadAndInstall(ctx); err != nil {
		// The updater doesn't export this error.
		if strings.Contains(err.Error(), "digest mismatch") {
			return errors.New("the download doesn't match the release's checksum, so it wasn't installed; try again, or use the download page")
		}
		return fmt.Errorf("could not install the update: %w", err)
	}
	if reason := s.busy(); reason != "" {
		return errors.New(reason)
	}
	if s.attempt != "" {
		err := os.MkdirAll(filepath.Dir(s.attempt), 0o700)
		if err == nil {
			data, _ := json.Marshal(updateAttempt{Version: version})
			err = os.WriteFile(s.attempt, data, 0o600)
		}
		if err != nil {
			log.Printf("Could not record desktop update attempt: %v", err)
		}
	}
	if err := s.installer.Restart(ctx); err != nil {
		if s.attempt != "" {
			_ = os.Remove(s.attempt)
		}
		return fmt.Errorf("could not restart openroute: %w", err)
	}
	return nil
}

func (s *UpdateService) installBlocked() string {
	if s.blocked != nil {
		if reason := s.blocked(); reason != "" {
			return reason
		}
	}
	if s.installer == nil {
		return "This build can't update itself."
	}
	return ""
}

func executableUpdateBlocked() string {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		exe = ""
	}
	return updateBlocked(runtime.GOOS, exe, updateFolderWritable)
}

func updateBlocked(goos, exe string, writable func(string) bool) string {
	const unsupported = "openroute can't update itself on this system. Download the new version instead."
	const build = "This build can't update itself."
	const readOnly = "openroute can't write to the folder it is installed in. Download the new version instead."
	if goos != "darwin" && goos != "windows" {
		return unsupported
	}
	if exe == "" {
		return build
	}
	folder := filepath.Dir(exe)
	if goos == "darwin" {
		if strings.Contains(filepath.ToSlash(exe), "/AppTranslocation/") {
			return "Move openroute to your Applications folder, open it from there, then update."
		}
		for !strings.HasSuffix(filepath.Base(folder), ".app") {
			parent := filepath.Dir(folder)
			if parent == folder {
				return build
			}
			folder = parent
		}
		folder = filepath.Dir(folder)
	}
	if !writable(folder) {
		return readOnly
	}
	return ""
}

func updateFolderWritable(folder string) bool {
	f, err := os.CreateTemp(folder, ".openroute-update-*")
	if err != nil {
		return false
	}
	closeErr := f.Close()
	return os.Remove(f.Name()) == nil && closeErr == nil
}

func updateBusy(chats int, brief bool, requests int64) string {
	var running []string
	switch {
	case chats == 1:
		running = append(running, "a chat")
	case chats > 1:
		running = append(running, fmt.Sprintf("%d chats", chats))
	}
	if brief {
		running = append(running, "a brief")
	}
	switch {
	case requests == 1:
		running = append(running, "an API request")
	case requests > 1:
		running = append(running, fmt.Sprintf("%d API requests", requests))
	}
	switch len(running) {
	case 0:
		return ""
	case 1:
		if chats <= 1 && requests <= 1 {
			return running[0] + " is still running. Wait for it to finish or stop it, then update."
		}
	case 3:
		running = []string{strings.Join(running[:2], ", ") + ",", running[2]}
	}
	return strings.Join(running, " and ") + " are still running. Wait for them to finish or stop them, then update."
}

func updateAsset(req updater.CheckRequest, assets []github.ReleaseAsset) int {
	var name string
	switch req.Platform {
	case "darwin":
		name = "openroute-desktop-darwin-universal.zip"
	case "windows":
		if req.Arch != "amd64" && req.Arch != "arm64" {
			return -1
		}
		name = "openroute-desktop-windows-" + req.Arch + ".exe"
	default:
		return -1
	}
	for i, asset := range assets {
		if asset.Name == name {
			return i
		}
	}
	return -1
}

func initUpdateInstaller(installer *updater.Updater) error {
	if installer == nil {
		return errors.New("the updater is unavailable")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second
	provider, err := github.New(github.Config{
		Repository:    update.Repository,
		BaseURL:       updateBaseURL,
		ChecksumAsset: "SHA256SUMS.txt",
		HTTPClient:    &http.Client{Transport: transport},
		AssetMatcher:  updateAsset,
	})
	if err != nil {
		return err
	}
	return installer.Init(updater.Config{
		CurrentVersion: cli.Version,
		Providers:      []updater.Provider{provider},
		Window:         updater.WindowNone,
	})
}
