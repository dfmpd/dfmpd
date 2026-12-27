// dfmpc is an independent client; it never starts or manages the daemon.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/dfmpd/dfmpd/internal/core"
	"github.com/dfmpd/dfmpd/internal/ipc"
	"github.com/dfmpd/dfmpd/internal/media"
	"github.com/dfmpd/dfmpd/internal/source/local"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("dfmpc", flag.ContinueOnError)
	flags.SetOutput(stderr)
	socket := flags.String("socket", "", "daemon Unix socket (default: XDG_RUNTIME_DIR/dfmpd/control.sock)")
	compact := flags.Bool("json", false, "compact JSON output")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: dfmpc [--socket PATH] [--json] doctor|status|state|watch|play [FILE]|pause|resume|toggle|stop|seek SECONDS|volume PERCENT|next|previous|info\n       dfmpc [options] sources|instances|use INSTANCE|reload|search [INSTANCE] QUERY [--offset N --limit N]|browse [INSTANCE]\n       dfmpc [options] queue add FILE|add INSTANCE ITEM|list [--offset N --limit N]|remove ID|play ID\n       dfmpc [options] metadata|artwork|lyrics [INSTANCE ITEM]\n       dfmpc [options] artwork save DESTINATION")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *socket == "" {
		runtime := os.Getenv("XDG_RUNTIME_DIR")
		if !filepath.IsAbs(runtime) {
			return errors.New("XDG_RUNTIME_DIR must be absolute, or supply --socket")
		}
		*socket = filepath.Join(runtime, "dfmpd", "control.sock")
	}
	if len(flags.Args()) == 1 && flags.Args()[0] == "doctor" {
		return doctor(ctx, *socket, stdout, *compact)
	}
	if !*compact && len(flags.Args()) == 1 && (flags.Args()[0] == "state" || flags.Args()[0] == "status") {
		var s core.Snapshot
		if e := ipc.Call(ctx, *socket, "player.state", nil, &s); e != nil {
			return fmt.Errorf("cannot contact daemon (run dfmpc doctor): %w", e)
		}
		return printState(stdout, s)
	}
	if len(flags.Args()) == 1 && flags.Args()[0] == "watch" {
		return ipc.Watch(ctx, *socket, func(raw json.RawMessage) error { _, e := fmt.Fprintln(stdout, string(raw)); return e })
	}
	if len(flags.Args()) > 0 && flags.Args()[0] == "lyrics" {
		return fetchLyrics(ctx, *socket, flags.Args()[1:], stdout, *compact)
	}
	if len(flags.Args()) == 3 && flags.Args()[0] == "artwork" && flags.Args()[1] == "save" {
		return saveArtwork(ctx, *socket, flags.Args()[2])
	}
	method, params, err := command(flags.Args())
	if err != nil {
		return err
	}
	var result json.RawMessage
	if err := ipc.Call(ctx, *socket, method, params, &result); err != nil {
		return err
	}
	encoder := json.NewEncoder(stdout)
	if !*compact {
		encoder.SetIndent("", "  ")
	}
	return encoder.Encode(result)
}
func command(args []string) (string, any, error) {
	invalid := func() (string, any, error) { return "", nil, errors.New("invalid command; use dfmpc --help") }
	if len(args) == 0 {
		return invalid()
	}
	switch args[0] {
	case "state", "sources", "instances", "toggle":
		if len(args) != 1 {
			return invalid()
		}
		method := map[string]string{"state": "player.state", "sources": "source.list", "instances": "connector.list", "toggle": "player.toggle"}[args[0]]
		return method, nil, nil
	case "volume":
		if len(args) != 2 {
			return invalid()
		}
		v, e := strconv.ParseFloat(args[1], 64)
		if e != nil || v < 0 || v > 100 || math.IsNaN(v) || math.IsInf(v, 0) {
			return invalid()
		}
		return "playback.volume", map[string]float64{"percent": v}, nil
	case "reload":
		if len(args) != 1 {
			return invalid()
		}
		return "daemon.reload", nil, nil
	case "use":
		if len(args) != 2 || args[1] == "" {
			return invalid()
		}
		return "source.select", map[string]string{"instance_id": args[1]}, nil
	case "search", "browse":
		min := 1
		instance := ""
		q := ""
		words := []string{}
		for _, arg := range args[1:] {
			if strings.HasPrefix(arg, "--") {
				break
			}
			words = append(words, arg)
		}
		if args[0] == "search" {
			if len(words) == 1 {
				q = words[0]
				min = 2
			} else if len(words) == 2 {
				instance = words[0]
				q = words[1]
				min = 3
			} else {
				return invalid()
			}
		} else {
			if len(words) > 1 {
				return invalid()
			}
			if len(words) == 1 {
				instance = words[0]
				min = 2
			}
		}
		f := flag.NewFlagSet("source query", flag.ContinueOnError)
		f.SetOutput(io.Discard)
		offset := f.Int("offset", 0, "")
		limit := f.Int("limit", 20, "")
		if e := f.Parse(args[min:]); e != nil || f.NArg() != 0 || *offset < 0 || *limit < 1 || *limit > 50 {
			return invalid()
		}
		return "source." + args[0], map[string]any{"instance_id": instance, "query": q, "offset": *offset, "limit": *limit}, nil
	case "metadata", "artwork":
		params, e := informationParams(args[1:])
		if e != nil {
			return invalid()
		}
		return "media." + args[0], params, nil
	case "info", "status", "pause", "resume", "stop", "next", "previous":
		if len(args) != 1 {
			return invalid()
		}
		switch args[0] {
		case "info":
			return "daemon.info", nil, nil
		case "next", "previous":
			return "queue." + args[0], nil, nil
		default:
			return "playback." + args[0], nil, nil
		}
	case "play":
		if len(args) == 1 {
			return "player.start", nil, nil
		}
		if len(args) != 2 {
			return invalid()
		}
		identity, err := local.Identity(args[1])
		if err != nil {
			return "", nil, err
		}
		return "playback.play", struct {
			Location string `json:"location"`
		}{identity.ItemID}, nil
	case "seek":
		if len(args) != 2 {
			return invalid()
		}
		seconds, err := strconv.ParseFloat(args[1], 64)
		if err != nil || seconds < 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
			return "", nil, errors.New("seek requires finite, nonnegative seconds")
		}
		return "playback.seek", struct {
			Seconds float64 `json:"seconds"`
		}{seconds}, nil
	case "queue":
		if len(args) < 2 {
			return invalid()
		}
		switch args[1] {
		case "add":
			if len(args) == 4 {
				return "queue.add", struct {
					Identity media.Identity `json:"identity"`
				}{media.Identity{SourceID: args[2], ItemID: args[3]}}, nil
			}
			if len(args) != 3 {
				return invalid()
			}
			identity, err := local.Identity(args[2])
			if err != nil {
				return "", nil, err
			}
			return "queue.add", struct {
				Identity media.Identity `json:"identity"`
			}{identity}, nil
		case "remove", "play":
			if len(args) != 3 || args[2] == "" {
				return invalid()
			}
			return "queue." + args[1], struct {
				EntryID string `json:"entry_id"`
			}{args[2]}, nil
		case "list":
			f := flag.NewFlagSet("queue list", flag.ContinueOnError)
			f.SetOutput(io.Discard)
			offset := f.Int("offset", 0, "offset")
			limit := f.Int("limit", core.DefaultPageLimit, "limit")
			if err := f.Parse(args[2:]); err != nil {
				return "", nil, err
			}
			if f.NArg() != 0 || *offset < 0 || *limit < 1 || *limit > core.MaxPageLimit {
				return invalid()
			}
			return "queue.list", struct {
				Offset int `json:"offset"`
				Limit  int `json:"limit"`
			}{*offset, *limit}, nil
		}
	}
	return invalid()
}
