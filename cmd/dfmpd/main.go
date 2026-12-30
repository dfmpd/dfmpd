// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

// dfmpd hosts one foreground playback session and its local client IPC.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/dfmpd/dfmpd/internal/connector"
	"os"
	"os/signal"
	"reflect"
	"syscall"

	"github.com/dfmpd/dfmpd/internal/config"
	"github.com/dfmpd/dfmpd/internal/core"
	"github.com/dfmpd/dfmpd/internal/ipc"
	"github.com/dfmpd/dfmpd/internal/keyring"
	"github.com/dfmpd/dfmpd/internal/library"
	"github.com/dfmpd/dfmpd/internal/playback/plugin"
	"github.com/dfmpd/dfmpd/internal/playerprocess"
	"github.com/dfmpd/dfmpd/internal/setup"
	"github.com/dfmpd/dfmpd/internal/source/local"
)

func main() {
	var args pluginArgs
	flag.Var(&args, "playback-plugin-arg", "argument passed verbatim to Playback plugin (repeatable)")
	checkOnly := flag.Bool("check", false, "validate configuration without starting playback or contacting services")
	bootPath := flag.String("boot", "", "bootstrap TOML path (default: XDG config directory)")
	instance := flag.String("playback-instance", "", "override selected Playback instance")
	clearArgs := flag.Bool("playback-plugin-args-clear", false, "replace selected instance arguments with an empty array")
	pluginPath := flag.String("playback-plugin", "", "explicit Playback plugin executable path (override selected instance executable)")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: dfmpd [-boot path] [-playback-instance name] [-playback-plugin path] [-playback-plugin-arg=value ... | -playback-plugin-args-clear]")
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var overrides config.Overrides
	bootSpecified := false
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "boot":
			bootSpecified = true
		case "playback-plugin":
			overrides.Executable = pluginPath
		case "playback-instance":
			overrides.Instance = instance
		case "playback-plugin-arg":
			a := []string(args)
			overrides.Args = &a
		}
	})
	if *clearArgs {
		if overrides.Args != nil {
			fmt.Fprintln(os.Stderr, "argument overrides and args-clear are mutually exclusive")
			os.Exit(2)
		}
		empty := []string{}
		overrides.Args = &empty
	}
	path := *bootPath
	if path == "" && bootSpecified {
		fmt.Fprintln(os.Stderr, "empty -boot path")
		os.Exit(2)
	}
	if path == "" {
		var err error
		path, err = config.DefaultBoot()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	selected, err := config.Load(ctx, path, overrides)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *checkOnly {
		fmt.Fprintln(os.Stdout, "configuration valid")
		return
	}
	loader := func(ctx context.Context) ([]connector.Options, string, []string, error) {
		next, e := config.Load(ctx, path, overrides)
		if e != nil {
			return nil, "", nil, errors.New("configuration reload failed")
		}
		if next.Instance != selected.Instance || next.ExpectedName != selected.ExpectedName || !reflect.DeepEqual(next.Command, selected.Command) {
			return nil, "", nil, errors.New("Playback changes require daemon restart")
		}
		if !reflect.DeepEqual(next.Players, selected.Players) {
			return nil, "", nil, errors.New("Player registration changes require daemon restart")
		}
		if next.QueueState != selected.QueueState {
			return nil, "", nil, errors.New("Queue persistence changes require daemon restart")
		}
		if next.AllowUnavailableConnectors != selected.AllowUnavailableConnectors {
			return nil, "", nil, errors.New("connector startup policy changes require daemon restart")
		}
		return next.Connectors, next.DefaultSource, next.MetadataProviders, nil
	}
	if err := runSelectedWithReload(ctx, selected, loader); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type pluginArgs []string

func (a *pluginArgs) String() string         { return fmt.Sprint([]string(*a)) }
func (a *pluginArgs) Set(value string) error { *a = append(*a, value); return nil }
func runWithPlugin(ctx context.Context, pluginPath string, args ...string) (err error) {
	if pluginPath == "" {
		return errors.New("-playback-plugin is required")
	}
	return runSelected(ctx, config.Selection{Command: config.Command{Executable: pluginPath, Args: args}})
}
func runSelected(ctx context.Context, selected config.Selection) error {
	return runSelectedWithReload(ctx, selected, nil)
}
func runSelectedWithReload(ctx context.Context, selected config.Selection, loader library.Loader) (err error) {
	socket, err := ipc.ListenRecover(os.Getenv("XDG_RUNTIME_DIR"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, socket.Close()) }()
	adapter, err := plugin.OpenExpected(ctx, selected.Command.Executable, selected.ExpectedName, selected.Command.Args...)
	if err != nil {
		return err
	}
	secrets := keyring.New()
	collection, err := library.OpenWithAvailability(ctx, selected.Connectors, selected.AllowUnavailableConnectors, secrets)
	if err != nil {
		_ = adapter.Close()
		return err
	}
	defer func() { err = errors.Join(err, collection.Close()) }()
	if e := collection.SetMetadataProviders(selected.MetadataProviders); e != nil {
		_ = adapter.Close()
		return e
	}
	collection.SetLoader(loader)
	if selected.DefaultSource != "" {
		if e := collection.Select(selected.DefaultSource); e != nil {
			_ = adapter.Close()
			return e
		}
	}
	resolvers := collection.Resolvers()
	resolvers[local.ID] = local.Resolver{}
	session, e := core.NewPersistent(ctx, adapter, resolvers, selected.QueueState)
	if e != nil {
		_ = adapter.Close()
		return e
	}
	defer func() { err = errors.Join(err, session.Close()) }()
	stopInformation := collection.ObserveCurrent(ctx, session)
	defer stopInformation()
	players := playerprocess.Start(selected.Players, socket.Path())
	defer func() { err = errors.Join(err, players.Close()) }()
	fmt.Fprintln(os.Stderr, "dfmpd listening on", socket.Path())
	var registration *setup.Manager
	if selected.BootPath != "" {
		registration = setup.New(selected.BootPath, secrets, func(ctx context.Context) (any, error) { return collection.ReloadConfigured(ctx, session.UpdateSources) })
	}
	return ipc.ServeWithServices(ctx, socket.UnixListener, session, ipc.Services{Library: collection, Players: players, Credentials: secrets, Setup: registration})
}
