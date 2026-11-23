// dfmpd hosts one foreground playback session and its local client IPC.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/dfmpd/dfmpd/internal/core"
	"github.com/dfmpd/dfmpd/internal/ipc"
	"github.com/dfmpd/dfmpd/internal/playback/plugin"
	"github.com/dfmpd/dfmpd/internal/source"
	"github.com/dfmpd/dfmpd/internal/source/local"
)

func main() {
	var args pluginArgs
	flag.Var(&args, "playback-plugin-arg", "argument passed verbatim to Playback plugin (repeatable)")
	pluginPath := flag.String("playback-plugin", "", "explicit Playback plugin executable path (required)")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: dfmpd -playback-plugin path [-playback-plugin-arg=value ...]")
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := runWithPlugin(ctx, *pluginPath, args...); err != nil {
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
	socket, err := ipc.Listen(os.Getenv("XDG_RUNTIME_DIR"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, socket.Close()) }()
	adapter, err := plugin.Open(ctx, pluginPath, args...)
	if err != nil {
		return err
	}
	session := core.NewWithSources(ctx, adapter, map[string]source.Resolver{local.ID: local.Resolver{}})
	defer func() { err = errors.Join(err, session.Close()) }()
	fmt.Fprintln(os.Stderr, "dfmpd listening on", socket.Path())
	return ipc.Serve(ctx, socket.UnixListener, session)
}
