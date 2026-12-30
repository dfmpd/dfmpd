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
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/dfmpd/dfmpd/internal/core"
	"github.com/dfmpd/dfmpd/internal/i18n"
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
func run(ctx context.Context, args []string, stdout, stderr io.Writer) (err error) {
	flags := flag.NewFlagSet("dfmpc", flag.ContinueOnError)
	flags.SetOutput(stderr)
	socket := flags.String("socket", "", "daemon Unix socket (default: XDG_RUNTIME_DIR/dfmpd/control.sock)")
	compact := flags.Bool("json", false, "machine-readable JSON instead of formatted text")
	language := flags.String("lang", "", "display language: ja or en (default: locale)")
	catalog, _ := i18n.Resolve("", os.Getenv)
	defer func() {
		if !*compact {
			err = catalog.Error(err)
		}
	}()
	flags.Usage = func() {
		help, _ := i18n.Resolve(*language, os.Getenv)
		fmt.Fprintln(stderr, help.Text("help.intro"))
		fmt.Fprintln(stderr, "usage: dfmpc [--socket PATH] [--json] doctor|status|state|watch|play [FILE]|pause|resume|toggle|stop|seek SECONDS|volume PERCENT|next|previous|info\n       dfmpc [options] sources|instances|use INSTANCE|reload|search [INSTANCE] QUERY [--offset N --limit N]|browse [INSTANCE]\n       dfmpc [options] queue add FILE|add INSTANCE ITEM|list [--offset N --limit N]|remove ID|play ID\n       dfmpc [options] metadata|artwork|lyrics|chapters [INSTANCE ITEM]\n       dfmpc [options] artwork save DESTINATION")
		fmt.Fprintln(stderr, "       dfmpc [options] chapter N; metadata|chapters [INSTANCE ITEM] --refresh")
		fmt.Fprintln(stderr, "       dfmpc [options] setup [status|describe IMPLEMENTATION|add IMPLEMENTATION --id NAME --set FIELD=VALUE --secret-stdin FIELD --default]")
		fmt.Fprintln(stderr, "       dfmpc [options] credential status|delete INSTANCE REF; credential set INSTANCE REF --stdin")
		fmt.Fprintln(stderr, "       dfmpc [options] players|repeat off|track|queue|shuffle on|off\n       dfmpc [options] albums|artists|playlists [INSTANCE] [--offset N --limit N]\n       dfmpc [options] browse INSTANCE --parent-kind artist|album|playlist --parent ID\n       dfmpc [options] play album|playlist INSTANCE ID\n       dfmpc [options] queue add-many INSTANCE ID...|move ID [BEFORE_ID]|clear|modes|album INSTANCE ID|playlist INSTANCE ID")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	catalog, err = i18n.Resolve(*language, os.Getenv)
	if err != nil {
		return err
	}
	if *socket == "" {
		runtime := os.Getenv("XDG_RUNTIME_DIR")
		if !filepath.IsAbs(runtime) {
			return errors.New("XDG_RUNTIME_DIR must be absolute, or supply --socket")
		}
		*socket = filepath.Join(runtime, "dfmpd", "control.sock")
	}
	if a := flags.Args(); len(a) > 0 && a[0] == "setup" {
		return setupCommand(ctx, *socket, a[1:], os.Stdin, stdout, stderr, *compact, catalog)
	}
	if len(flags.Args()) == 1 && flags.Args()[0] == "doctor" {
		return doctorLocale(ctx, *socket, stdout, *compact, catalog)
	}
	if !*compact && len(flags.Args()) == 1 && (flags.Args()[0] == "state" || flags.Args()[0] == "status") {
		var s core.Snapshot
		if e := ipc.Call(ctx, *socket, "player.state", nil, &s); e != nil {
			return fmt.Errorf("cannot contact daemon (run dfmpc doctor): %w", e)
		}
		return writeResult(stdout, "player.state", s, false, catalog)
	}
	if len(flags.Args()) == 1 && flags.Args()[0] == "watch" {
		return ipc.Watch(ctx, *socket, func(raw json.RawMessage) error {
			if *compact {
				_, e := fmt.Fprintln(stdout, string(raw))
				return e
			}
			return writeResult(stdout, "player.changed", raw, false, catalog)
		})
	}
	if len(flags.Args()) > 0 && flags.Args()[0] == "lyrics" {
		return fetchLyrics(ctx, *socket, flags.Args()[1:], stdout, *compact, catalog)
	}
	if len(flags.Args()) == 3 && flags.Args()[0] == "artwork" && flags.Args()[1] == "save" {
		if e := saveArtwork(ctx, *socket, flags.Args()[2]); e != nil {
			return e
		}
		if *compact {
			return nil
		} // Preserve the file-writing command's machine-mode stdout.
		return writeResult(stdout, "artwork.saved", map[string]string{"saved_to": flags.Args()[2]}, false, catalog)
	}
	if a := flags.Args(); len(a) == 4 && a[0] == "play" && (a[1] == "album" || a[1] == "playlist") {
		return playCollection(ctx, *socket, a[1], a[2], a[3], stdout, *compact, catalog)
	}
	if a := flags.Args(); len(a) == 3 && a[0] == "play-url" {
		return playURI(ctx, *socket, a[1], a[2], stdout, *compact, catalog)
	}
	if a := flags.Args(); len(a) == 2 && a[0] == "play" {
		if uri, e := url.Parse(a[1]); e == nil && (uri.Scheme == "https" || uri.Scheme == "http") {
			return playURI(ctx, *socket, "", a[1], stdout, *compact, catalog)
		}
	}
	if a := flags.Args(); len(a) > 0 && a[0] == "credential" {
		return credentialCommand(ctx, *socket, a[1:], os.Stdin, stdout, *compact, catalog)
	}
	if a := flags.Args(); len(a) == 2 && a[0] == "chapter" {
		if e := playChapter(ctx, *socket, a[1]); e != nil {
			return e
		}
		return writeResult(stdout, "player.set_position", map[string]bool{"accepted": true}, *compact, catalog)
	}
	method, params, err := command(flags.Args())
	if err != nil {
		return err
	}
	var result json.RawMessage
	if err := ipc.Call(ctx, *socket, method, params, &result); err != nil {
		return err
	}
	return writeResult(stdout, method, result, *compact, catalog)
}
func command(args []string) (string, any, error) {
	invalid := func() (string, any, error) { return "", nil, i18n.MessageError("error.command") }
	if len(args) == 0 {
		return invalid()
	}
	switch args[0] {
	case "player":
		if len(args) != 3 || args[1] != "restart" {
			return invalid()
		}
		return "player.restart", map[string]string{"instance_id": args[2]}, nil
	case "import-url":
		if len(args) != 3 {
			return invalid()
		}
		return "queue.import_uri", map[string]string{"instance_id": args[1], "uri": args[2]}, nil
	case "repeat":
		if len(args) != 2 || (args[1] != "off" && args[1] != "track" && args[1] != "queue") {
			return invalid()
		}
		return "queue.configure", map[string]string{"repeat": args[1]}, nil
	case "shuffle":
		if len(args) != 2 || (args[1] != "on" && args[1] != "off") {
			return invalid()
		}
		return "queue.configure", map[string]bool{"shuffle": args[1] == "on"}, nil
	case "state", "sources", "instances", "players", "toggle":
		if len(args) != 1 {
			return invalid()
		}
		method := map[string]string{"state": "player.state", "sources": "source.list", "instances": "connector.list", "players": "player.instances", "toggle": "player.toggle"}[args[0]]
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
	case "search", "browse", "albums", "artists", "playlists":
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
		preset := ""
		if args[0] == "albums" || args[0] == "artists" || args[0] == "playlists" {
			preset = args[0]
		}
		collection := f.String("collection", preset, "")
		parentKind := f.String("parent-kind", "", "")
		parentID := f.String("parent", "", "")
		if e := f.Parse(args[min:]); e != nil || f.NArg() != 0 || *offset < 0 || *limit < 1 || *limit > 50 {
			return invalid()
		}
		if *collection != "" || *parentID != "" || *parentKind != "" {
			if args[0] == "search" {
				return invalid()
			}
			params := map[string]any{"instance_id": instance, "offset": *offset, "limit": *limit}
			if *parentID != "" || *parentKind != "" {
				if instance == "" || *parentID == "" || (*parentKind != "artist" && *parentKind != "album" && *parentKind != "playlist") {
					return invalid()
				}
				params["parent"] = map[string]string{"instance_id": instance, "kind": *parentKind, "id": *parentID}
			} else {
				if *collection != "artists" && *collection != "albums" && *collection != "playlists" {
					return invalid()
				}
				params["collection"] = *collection
			}
			return "source.children", params, nil
		}
		return "source." + args[0], map[string]any{"instance_id": instance, "query": q, "offset": *offset, "limit": *limit}, nil
	case "metadata", "artwork", "chapters":
		values := args[1:]
		refresh := false
		if len(values) > 0 && values[len(values)-1] == "--refresh" && args[0] != "artwork" {
			refresh = true
			values = values[:len(values)-1]
		}
		params, e := informationParams(values)
		if e != nil {
			return invalid()
		}
		if refresh {
			params["refresh"] = true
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
		case "album", "playlist":
			if len(args) != 4 {
				return invalid()
			}
			return "queue.add_collection", map[string]any{"subject": map[string]string{"instance_id": args[2], "kind": args[1], "id": args[3]}}, nil
		case "add-many":
			if len(args) < 4 || len(args) > core.MaxBatchEntries+3 {
				return invalid()
			}
			identities := make([]media.Identity, 0, len(args)-3)
			for _, id := range args[3:] {
				identities = append(identities, media.Identity{SourceID: args[2], ItemID: id})
			}
			return "queue.add_many", map[string]any{"identities": identities}, nil
		case "clear", "modes":
			if len(args) != 2 {
				return invalid()
			}
			method := "queue.clear"
			if args[1] == "modes" {
				method = "queue.configure"
			}
			return method, nil, nil
		case "move":
			if len(args) < 3 || len(args) > 4 {
				return invalid()
			}
			before := ""
			if len(args) == 4 {
				before = args[3]
			}
			return "queue.move", map[string]string{"entry_id": args[2], "before_id": before}, nil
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
