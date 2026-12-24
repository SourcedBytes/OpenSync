package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"openrouting/internal/config"
	"openrouting/internal/update"
)

const updateInterval = 24 * time.Hour

type updateNotice struct {
	now      func() time.Time
	checker  func(context.Context, string) ([]update.Release, error)
	terminal func() bool
	wait     time.Duration
	home     func() string
}

func defaultUpdateNotice() updateNotice {
	return updateNotice{
		now:     time.Now,
		checker: (update.Checker{}).Newer,
		terminal: func() bool {
			f, ok := Stderr.(*os.File)
			return ok && f != nil && term.IsTerminal(int(f.Fd()))
		},
		wait: time.Second,
		home: config.Home,
	}
}

type updateState struct {
	Checked  int64  `json:"checked"`
	Latest   string `json:"latest"`
	Notified int64  `json:"notified"`
}

func readUpdateState(path string, now time.Time) updateState {
	var state updateState
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &state) != nil ||
		state.Checked < 0 || state.Notified < 0 || state.Checked > now.Unix() || state.Notified > now.Unix() {
		return updateState{}
	}
	return state
}

func writeUpdateState(path string, state updateState) {
	f, err := os.CreateTemp(filepath.Dir(path), ".update-check-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(state)
	if closeErr := f.Close(); err == nil && closeErr == nil {
		_ = os.Rename(f.Name(), path)
	}
}

func updateDue(now time.Time, stamp int64) bool {
	return stamp == 0 || now.Unix()-stamp > int64(updateInterval/time.Second)
}

// start runs just before the command body; the returned function runs after its output.
func (n updateNotice) start(cmd *cobra.Command) func() {
	defer func() { _ = recover() }()
	for c := cmd; c != nil; c = c.Parent() {
		switch c.Name() {
		case "changelog", "completion", "__complete", "__completeNoDesc", "help", "serve":
			return nil
		}
	}
	if os.Getenv("OPENROUTE_NO_UPDATE_CHECK") != "" || os.Getenv("CI") != "" ||
		os.Getenv("OPENROUTE_DESKTOP_CLI") == "1" || !n.terminal() {
		return nil
	}
	home := n.home()
	if info, err := os.Stat(home); err != nil || !info.IsDir() {
		return nil
	}
	path := filepath.Join(home, "update-check.json")
	now := n.now()
	state := readUpdateState(path, now)
	var result <-chan string
	var ctx context.Context
	var cancel context.CancelFunc
	if updateDue(now, state.Checked) {
		ctx, cancel = context.WithTimeout(cmd.Context(), 5*time.Second)
		ready := make(chan string, 1)
		result = ready
		go func() {
			defer close(ready)
			defer func() { _ = recover() }()
			if releases, err := n.checker(ctx, Version); err == nil {
				latest := ""
				if len(releases) > 0 {
					latest = releases[0].Version
				}
				ready <- latest
			}
		}()
	}
	return func() {
		defer func() { _ = recover() }()
		before := state
		if result != nil {
			defer cancel()
			timer := time.NewTimer(n.wait)
			defer timer.Stop()
			select {
			case latest, ok := <-result:
				if ok {
					state.Latest = latest
				}
			case <-ctx.Done():
			case <-timer.C:
			}
		}
		now := n.now()
		if result != nil {
			state.Checked = now.Unix()
		}
		if order, err := update.Compare(state.Latest, Version); err == nil && order > 0 && updateDue(now, state.Notified) {
			latest := strings.TrimPrefix(state.Latest, "v")
			fmt.Fprintf(Stderr, "\nopenroute %s is available (you have %s).\nWhat's new and downloads: https://github.com/%s/releases/tag/v%s\n",
				latest, Version, update.Repository, latest)
			state.Notified = now.Unix()
		}
		if state != before {
			writeUpdateState(path, state)
		}
	}
}
