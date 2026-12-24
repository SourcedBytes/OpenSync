package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"openrouting/internal/apikey"
	"openrouting/internal/apiserver"
	"openrouting/internal/config"
	"openrouting/internal/ojson"
	"openrouting/internal/projects"
)

func (a *app) keyCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "key", Short: "manage API keys"}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "create NAME",
			Short: "create an API key",
			Args:  exactArgs(1, "NAME"),
			RunE: func(cmd *cobra.Command, args []string) error {
				return a.do(func() (int, error) { return cmdKeyCreate(args[0]) })
			},
		},
		&cobra.Command{
			Use:     "list",
			Aliases: []string{"ls"},
			Short:   "list API keys",
			Args:    noArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				return a.do(cmdKeyList)
			},
		},
		&cobra.Command{
			Use:     "revoke NAME",
			Aliases: []string{"rm"},
			Short:   "revoke an API key",
			Args:    exactArgs(1, "NAME"),
			RunE: func(cmd *cobra.Command, args []string) error {
				return a.do(func() (int, error) { return cmdKeyRevoke(args[0]) })
			},
		},
	)
	return cmd
}

func cmdKeyCreate(name string) (int, error) {
	token, _, err := apikey.DefaultStore().Create(name)
	if err != nil {
		return 1, err
	}
	if _, err := fmt.Fprintf(Stdout, "%s\nSave this key now: it is not shown again.\n", token); err != nil {
		return 1, err
	}
	return 0, nil
}

func cmdKeyList() (int, error) {
	keys, err := apikey.DefaultStore().List()
	if err != nil {
		return 1, err
	}
	w := tabwriter.NewWriter(Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tPREFIX\tCREATED\tLAST USED")
	for _, key := range keys {
		lastUsed := "never"
		if !key.LastUsed.IsZero() {
			lastUsed = key.LastUsed.UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", key.Name, key.Prefix, key.Created.UTC().Format(time.RFC3339), lastUsed)
	}
	if err := w.Flush(); err != nil {
		return 1, err
	}
	return 0, nil
}

func cmdKeyRevoke(name string) (int, error) {
	if err := apikey.DefaultStore().Revoke(name); err != nil {
		return 1, err
	}
	return 0, nil
}

func (a *app) serveCommand() *cobra.Command {
	var dir string
	var maxConcurrent int
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "serve the API on localhost",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.do(func() (int, error) { return cmdServe(a.cwd(), dir, a.v.GetInt("port"), maxConcurrent) })
		},
	}
	f := cmd.Flags()
	f.Int("port", 8787, "loopback port (env OPENROUTE_PORT)")
	a.bind("port", f.Lookup("port"))
	f.StringVar(&dir, "dir", filepath.Join(config.Home(), "api-workdir"), "API working directory")
	f.IntVar(&maxConcurrent, "max-concurrent", 4, "maximum concurrent requests")
	return cmd
}

func cmdServe(root, dir string, port, maxConcurrent int) (int, error) {
	load := func() (*ojson.Object, error) {
		project, err := projects.Resolve(root, false)
		if err != nil {
			return nil, err
		}
		return config.Load(project.ConfigPath())
	}
	store := apikey.DefaultStore()
	cfg, err := load()
	if err != nil {
		return 1, err
	}
	models := apiserver.ModelsFor(cfg)
	keys, err := store.List()
	if err != nil {
		return 1, err
	}
	server, err := apiserver.Listen(port, apiserver.LocalConfig(load, store, dir, maxConcurrent))
	if err != nil {
		return 1, err
	}
	// runner.HandleSignals exits at once on these signals, which would leave
	// running CLIs behind; serve shuts down itself instead.
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
	signal.Reset(signals...)
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	defer stop()

	fmt.Fprintf(Stdout, "openroute API on http://%s/v1\n", server.Addr())
	fmt.Fprintln(Stdout, "Models:")
	for _, model := range models {
		fmt.Fprintln(Stdout, "  "+model.ID)
	}
	if len(keys) == 0 {
		fmt.Fprintln(Stdout, "No API keys yet: create one with `openroute key create NAME`")
	}

	select {
	case err := <-server.Done():
		if err != nil {
			return 1, err
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}
	return 0, nil
}
