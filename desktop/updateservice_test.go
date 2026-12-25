package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"openrouting/internal/cli"
	"openrouting/internal/update"

	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

type testUpdateInstaller struct {
	check    func(context.Context) (*updater.Release, error)
	download func(context.Context) error
	restart  func(context.Context) error
}

func (i testUpdateInstaller) Check(ctx context.Context) (*updater.Release, error) {
	return i.check(ctx)
}

func (i testUpdateInstaller) DownloadAndInstall(ctx context.Context) error {
	return i.download(ctx)
}

func (i testUpdateInstaller) Restart(ctx context.Context) error {
	return i.restart(ctx)
}

func TestUpdateInstall(t *testing.T) {
	valid := &updater.Release{Version: "1.0.0", Verification: &updater.Verification{DigestAlgo: "sha256", Digest: make([]byte, 32)}}
	cause := errors.New("test failure")
	for _, tc := range []struct {
		name, blocked, busy, busyLater, want, calls string
		noInstaller, unwritable                     bool
		release                                     *updater.Release
		checkErr, installErr, restartErr            error
	}{
		{name: "blocked", blocked: "blocked here", want: "blocked here"},
		{name: "no installer", noInstaller: true, want: "This build can't update itself."},
		{name: "busy", busy: "a chat is running", want: "a chat is running", calls: "busy"},
		{name: "check fails", checkErr: cause, want: "could not check for updates", calls: "busy,check"},
		{name: "up to date", want: "check again", calls: "busy,check"},
		{name: "wrong version", release: &updater.Release{Version: "2.0.0", Verification: valid.Verification}, want: "check again", calls: "busy,check"},
		{name: "no verification", release: &updater.Release{Version: valid.Version}, want: "use the download page", calls: "busy,check"},
		{name: "wrong algorithm", release: &updater.Release{Version: valid.Version, Verification: &updater.Verification{DigestAlgo: "sha512", Digest: make([]byte, 32)}}, want: "use the download page", calls: "busy,check"},
		{name: "wrong digest size", release: &updater.Release{Version: valid.Version, Verification: &updater.Verification{DigestAlgo: "sha256", Digest: make([]byte, 31)}}, want: "use the download page", calls: "busy,check"},
		{name: "wrong checksum", release: valid, installErr: errors.New("updater: digest mismatch"), want: "doesn't match the release's checksum", calls: "busy,check,install"},
		{name: "install fails", release: valid, installErr: cause, want: "could not install the update", calls: "busy,check,install"},
		{name: "busy before restart", release: valid, busyLater: "a brief is running", want: "a brief is running", calls: "busy,check,install,busy"},
		{name: "restart fails", release: valid, restartErr: cause, want: "could not restart openroute", calls: "busy,check,install,busy,restart"},
		{name: "success", release: valid, calls: "busy,check,install,busy,restart"},
		{name: "unwritable attempt", release: valid, calls: "busy,check,install,busy,restart", unwritable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			folder := filepath.Join(t.TempDir(), "data")
			if tc.unwritable {
				if err := os.WriteFile(folder, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			s := &UpdateService{
				attempt: filepath.Join(folder, "desktop-update.json"),
				blocked: func() string { return tc.blocked },
				busy: func() string {
					calls = append(calls, "busy")
					if len(calls) > 1 {
						return tc.busyLater
					}
					return tc.busy
				},
			}
			if !tc.noInstaller {
				s.installer = testUpdateInstaller{
					check: func(context.Context) (*updater.Release, error) {
						calls = append(calls, "check")
						return tc.release, tc.checkErr
					},
					download: func(context.Context) error {
						calls = append(calls, "install")
						return tc.installErr
					},
					restart: func(context.Context) error {
						calls = append(calls, "restart")
						if !tc.unwritable {
							data, err := os.ReadFile(s.attempt)
							if want := `{"version":"` + valid.Version + `"}`; err != nil || string(data) != want {
								t.Errorf("attempt at restart = %q, %v; want %q", data, err, want)
							}
							if runtime.GOOS != "windows" {
								info, err := os.Stat(s.attempt)
								if err != nil {
									t.Error(err)
								} else if mode := info.Mode().Perm(); mode != 0o600 {
									t.Errorf("attempt mode = %o, want 600", mode)
								}
							}
						}
						return tc.restartErr
					},
				}
			}
			err := s.Install(valid.Version)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("Install error = %v, want %q", err, tc.want)
			}
			if (tc.checkErr != nil || errors.Is(tc.installErr, cause) || tc.restartErr != nil) && !errors.Is(err, cause) {
				t.Errorf("Install error %v does not wrap %v", err, cause)
			}
			if got := strings.Join(calls, ","); got != tc.calls {
				t.Errorf("calls = %q, want %q", got, tc.calls)
			}
			if tc.want != "" {
				if _, err := os.Stat(s.attempt); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("attempt after failed install: stat error = %v, want not exist", err)
				}
			}
		})
	}
}

func TestFailedUpdate(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		want       *FailedUpdate
	}{
		{name: "missing"},
		{name: "invalid JSON", data: `{"version":`},
		{name: "bad version", data: `{"version":"bogus"}`},
		{name: "same version", data: `{"version":"` + cli.Version + `"}`},
		{name: "older version", data: `{"version":"0.0.0"}`},
		{name: "newer version", data: `{"version":"99.0.0"}`, want: &FailedUpdate{
			Version: "99.0.0", Current: cli.Version, URL: "https://github.com/" + update.Repository + "/releases/tag/v99.0.0",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &UpdateService{attempt: filepath.Join(t.TempDir(), "desktop-update.json")}
			if tc.data != "" {
				if err := os.WriteFile(s.attempt, []byte(tc.data), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got := s.FailedUpdate()
			if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
				t.Errorf("FailedUpdate() = %+v, want %+v", got, tc.want)
			}
			if _, err := os.Stat(s.attempt); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("attempt after first call: stat error = %v, want not exist", err)
			}
			if again := s.FailedUpdate(); again != got {
				t.Errorf("second FailedUpdate() = %+v, want cached %+v", again, got)
			}
		})
	}
}

func TestUpdateInstallConcurrent(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	s := &UpdateService{
		busy: func() string { return "" },
		installer: testUpdateInstaller{check: func(context.Context) (*updater.Release, error) {
			close(entered)
			<-release
			return nil, nil
		}},
	}
	first := make(chan error, 1)
	go func() { first <- s.Install("1.0.0") }()
	select {
	case <-entered:
	case err := <-first:
		t.Fatalf("first install returned early: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("first install did not reach Check")
	}
	second := make(chan error, 1)
	go func() { second <- s.Install("1.0.0") }()
	select {
	case err := <-second:
		if err == nil || err.Error() != "an update is already in progress" {
			t.Errorf("second install error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second install waited for the first")
	}
}

func TestUpdateBlocked(t *testing.T) {
	dir := t.TempDir()
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("initial directory contents: %v, %v", entries, err)
	}
	for _, tc := range []struct{ goos, exe, want string }{
		{"linux", "openroute", "openroute can't update itself on this system. Download the new version instead."},
		{"freebsd", "openroute", "openroute can't update itself on this system. Download the new version instead."},
		{"darwin", "openroute", "This build can't update itself."},
		{"darwin", "Openroute.app/Contents/MacOS/openroute", ""},
		{"darwin", "AppTranslocation/UUID/d/Openroute.app/Contents/MacOS/openroute", "Move openroute to your Applications folder, open it from there, then update."},
		{"windows", "openroute.exe", ""},
		{"windows", "missing/openroute.exe", "openroute can't write to the folder it is installed in. Download the new version instead."},
	} {
		if got := updateBlocked(tc.goos, filepath.Join(dir, tc.exe), updateFolderWritable); got != tc.want {
			t.Errorf("%s %s: blocked = %q, want %q", tc.goos, tc.exe, got, tc.want)
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("directory after write probes: %v, %v", entries, err)
	}
	t.Run("unwritable folder", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("permission test requires non-root Unix")
		}
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Error(err)
			}
		}()
		const want = "openroute can't write to the folder it is installed in. Download the new version instead."
		for goos, exe := range map[string]string{"darwin": "Openroute.app/Contents/MacOS/openroute", "windows": "openroute.exe"} {
			if got := updateBlocked(goos, filepath.Join(dir, exe), updateFolderWritable); got != want {
				t.Errorf("%s: blocked = %q, want %q", goos, got, want)
			}
		}
	})
}

func TestUpdateBusy(t *testing.T) {
	for _, tc := range []struct {
		chats    int
		brief    bool
		requests int64
		want     string
	}{
		{0, false, 0, ""},
		{1, false, 0, "a chat is still running. Wait for it to finish or stop it, then update."},
		{0, true, 0, "a brief is still running. Wait for it to finish or stop it, then update."},
		{0, false, 1, "an API request is still running. Wait for it to finish or stop it, then update."},
		{0, false, 2, "2 API requests are still running. Wait for them to finish or stop them, then update."},
		{2, true, 0, "2 chats and a brief are still running. Wait for them to finish or stop them, then update."},
		{1, true, 2, "a chat, a brief, and 2 API requests are still running. Wait for them to finish or stop them, then update."},
	} {
		if got := updateBusy(tc.chats, tc.brief, tc.requests); got != tc.want {
			t.Errorf("updateBusy(%d, %t, %d) = %q, want %q", tc.chats, tc.brief, tc.requests, got, tc.want)
		}
	}
}

func TestUpdateAsset(t *testing.T) {
	assets := []github.ReleaseAsset{
		{Name: "openroute-desktop-darwin-arm64.zip"},
		{Name: "openroute-desktop-windows-arm64.exe.sig"},
		{Name: "openroute-desktop-windows-amd64.exe"},
		{Name: "openroute-desktop-darwin-universal.zip"},
		{Name: "openroute-desktop-windows-arm64.exe"},
		{Name: "openroute-desktop-windows-386.exe"},
	}
	for _, tc := range []struct {
		platform, arch string
		want           int
	}{
		{"darwin", "amd64", 3}, {"darwin", "arm64", 3}, {"windows", "amd64", 2},
		{"windows", "arm64", 4}, {"windows", "386", -1}, {"linux", "amd64", -1},
	} {
		if got := updateAsset(updater.CheckRequest{Platform: tc.platform, Arch: tc.arch}, assets); got != tc.want {
			t.Errorf("%s/%s: asset index = %d, want %d", tc.platform, tc.arch, got, tc.want)
		}
	}
	if got := updateAsset(updater.CheckRequest{Platform: "windows", Arch: "arm64"}, assets[:2]); got != -1 {
		t.Errorf("non-exact asset match: index = %d", got)
	}
}
