// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package config defines the experimental bootstrap and canonical startup model.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dfmpd/dfmpd/internal/connector"
	"github.com/dfmpd/dfmpd/internal/credentials"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

const Version = 1
const MaxSize = 64 * 1024

type Command struct {
	Executable string   `json:"executable"`
	Args       []string `json:"args"`
}
type Boot struct {
	Version    int     `json:"version"`
	ConfigLang Command `json:"configlang"`
	Files      struct {
		Plugins string `json:"plugins"`
		Daemon  string `json:"daemon"`
	} `json:"files"`
}
type Implementation struct {
	Categories   map[string]int `json:"categories,omitempty"`
	Kind         string         `json:"kind"`
	Executable   string         `json:"executable"`
	ExpectedName string         `json:"expected_name" toml:"expected_name"`
}
type Instance struct {
	Credentials    map[string]string `json:"credentials,omitempty"`
	Settings       json.RawMessage   `json:"settings,omitempty" toml:"-"`
	Implementation string            `json:"implementation"`
	Args           []string          `json:"args"`
	Config         string            `json:"config"`
}
type Registry struct {
	Implementations map[string]Implementation `json:"implementations"`
	Instances       map[string]Instance       `json:"instances"`
}
type Daemon struct {
	MetadataProviders          []string `json:"metadata_providers,omitempty" toml:"metadata_providers"`
	AllowUnavailableConnectors bool     `json:"allow_unavailable_connectors,omitempty" toml:"allow_unavailable_connectors"`
	Queue                      struct {
		Persist   bool   `json:"persist"`
		StateFile string `json:"state_file,omitempty" toml:"state_file"`
	} `json:"queue"`
	Players        []string `json:"players,omitempty"`
	SourceInstance string   `json:"source_instance,omitempty" toml:"source_instance"`
	Connectors     []string `json:"connectors,omitempty"`
	Playback       struct {
		Instance string `json:"instance"`
	} `json:"playback"`
}

// Request/Response are a one-shot ConfigLang contract, independent of Playback RPC.
type Request struct {
	Version int    `json:"version"`
	Plugins string `json:"plugins"`
	Daemon  string `json:"daemon"`
}
type Response struct {
	Version  int      `json:"version"`
	Registry Registry `json:"registry"`
	Daemon   Daemon   `json:"daemon"`
}
type Overrides struct {
	Instance   *string
	Executable *string
	Args       *[]string
}
type Selection struct {
	BootPath                   string
	MetadataProviders          []string
	AllowUnavailableConnectors bool
	QueueState                 string
	Players                    []Player
	DefaultSource              string
	Connectors                 []connector.Options
	Instance                   string
	Command                    Command
	ExpectedName               string
}

func Read(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read configuration %s: %w", path, err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxSize+1))
	if err != nil {
		return nil, errors.New("read configuration failed")
	}
	if len(b) > MaxSize {
		return nil, errors.New("configuration exceeds 64 KiB")
	}
	return b, nil
}
func TOML(data []byte, v any) error {
	if len(data) > MaxSize {
		return errors.New("configuration exceeds 64 KiB")
	}
	// Do not echo source fragments: configuration can contain credentials.
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(v); err != nil {
		return errors.New("invalid TOML configuration (unknown fields, syntax or types)")
	}
	return nil
}
func JSON(data []byte, v any) error {
	if len(data) > MaxSize {
		return errors.New("ConfigLang message exceeds 64 KiB")
	}
	check := json.NewDecoder(bytes.NewReader(data))
	if err := uniqueJSON(check); err != nil {
		return errors.New("invalid ConfigLang JSON or duplicate key")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return errors.New("invalid ConfigLang message")
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("trailing ConfigLang output")
	}
	return nil
}
func relative(base, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(base, path)
}
func DefaultBoot() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	if !filepath.IsAbs(base) {
		return "", errors.New("XDG_CONFIG_HOME must be absolute")
	}
	return filepath.Join(base, "dfmpd", "boot.toml"), nil
}
func LoadBoot(path string) (Boot, error) {
	var b Boot
	abs, err := filepath.Abs(path)
	if err != nil {
		return b, err
	}
	data, err := Read(abs)
	if err != nil {
		return b, err
	}
	if err = TOML(data, &b); err != nil {
		return b, err
	}
	if b.Version != Version || b.ConfigLang.Executable == "" || b.Files.Plugins == "" || b.Files.Daemon == "" {
		return b, errors.New("boot requires version=1, configlang.executable and both files")
	}
	base := filepath.Dir(abs)
	b.ConfigLang.Executable = relative(base, b.ConfigLang.Executable)
	b.Files.Plugins = relative(base, b.Files.Plugins)
	b.Files.Daemon = relative(base, b.Files.Daemon)
	return b, nil
}
func name(s string) bool {
	return s != "" && !strings.ContainsAny(s, "/\\\x00") && s != "." && s != ".."
}
func (r Response) Select(base string, o Overrides) (Selection, error) {
	var selected Selection
	if r.Version != Version {
		return selected, errors.New("unsupported ConfigLang version")
	}
	for id, impl := range r.Registry.Implementations {
		if !name(id) || (impl.Kind != "playback" && impl.Kind != "connector" && impl.Kind != "player") || impl.Executable == "" || impl.ExpectedName == "" {
			return selected, errors.New("invalid or unsupported implementation registration")
		}
	}
	for id, in := range r.Registry.Instances {
		if !name(id) {
			return selected, errors.New("invalid instance ID")
		}
		if _, ok := r.Registry.Implementations[in.Implementation]; !ok {
			return selected, errors.New("instance references unknown implementation")
		}
		if e := credentials.ValidateBindings(id, in.Credentials); e != nil {
			return selected, errors.New("invalid credential references")
		}
		if len(in.Credentials) > 0 && r.Registry.Implementations[in.Implementation].Kind != "connector" {
			return selected, errors.New("credential references require a connector")
		}
		if (in.Config != "" || len(in.Settings) > 0) && r.Registry.Implementations[in.Implementation].Kind == "playback" {
			return selected, errors.New("instance config transfer is not supported yet; use args")
		}
	}
	id := r.Daemon.Playback.Instance
	if o.Instance != nil {
		id = *o.Instance
	}
	in, ok := r.Registry.Instances[id]
	if !ok {
		return selected, errors.New("selected Playback instance is not registered")
	}
	impl := r.Registry.Implementations[in.Implementation]
	if impl.Kind != "playback" {
		return selected, errors.New("selected Playback instance has wrong kind")
	}
	selected = Selection{DefaultSource: r.Daemon.SourceInstance, Instance: id, Command: Command{Executable: relative(base, impl.Executable), Args: append([]string{}, in.Args...)}, ExpectedName: impl.ExpectedName}
	selected.AllowUnavailableConnectors = r.Daemon.AllowUnavailableConnectors
	if o.Executable != nil {
		if *o.Executable == "" {
			return selected, errors.New("empty executable override")
		}
		p, err := filepath.Abs(*o.Executable)
		if err != nil {
			return selected, err
		}
		selected.Command.Executable = p
	}
	if o.Args != nil {
		selected.Command.Args = append([]string{}, (*o.Args)...)
	}
	if len(r.Daemon.Players) > 8 {
		return Selection{}, errors.New("Player instance limit exceeded")
	}
	players := map[string]bool{}
	for _, id := range r.Daemon.Players {
		in, ok := r.Registry.Instances[id]
		impl := r.Registry.Implementations[in.Implementation]
		if !ok || players[id] || impl.Kind != "player" || in.Config != "" || len(in.Settings) != 0 {
			return Selection{}, errors.New("invalid Player activation (use literal args, not private settings)")
		}
		players[id] = true
		selected.Players = append(selected.Players, Player{ID: id, Command: Command{Executable: relative(base, impl.Executable), Args: append([]string{}, in.Args...)}})
	}
	seen := map[string]bool{}
	if len(r.Daemon.Connectors) > 16 {
		return Selection{}, errors.New("connector instance limit exceeded")
	}
	for _, id := range r.Daemon.Connectors {
		if seen[id] || id == "local" {
			return Selection{}, errors.New("duplicate or reserved connector instance")
		}
		seen[id] = true
		in, ok := r.Registry.Instances[id]
		if !ok {
			return Selection{}, errors.New("connector instance not registered")
		}
		impl := r.Registry.Implementations[in.Implementation]
		if impl.Kind != "connector" || len(impl.Categories) == 0 {
			return Selection{}, errors.New("connector kind/capabilities required")
		}
		for category, version := range impl.Categories {
			switch category {
			case "source", "metadata", "artwork", "lyrics":
			default:
				return Selection{}, errors.New("unsupported connector category")
			}
			if version != 1 {
				return Selection{}, errors.New("unsupported category version")
			}
		}
		settings := in.Settings
		if len(settings) == 0 {
			if in.Config != "" {
				return Selection{}, errors.New("ConfigLang did not parse instance settings")
			}
			settings = json.RawMessage(`{}`)
		}
		var object map[string]json.RawMessage
		if json.Unmarshal(settings, &object) != nil || object == nil {
			return Selection{}, errors.New("instance settings must be an object")
		}
		refs := map[string]string{}
		for field, ref := range in.Credentials {
			if _, exists := object[field]; exists {
				return Selection{}, errors.New("credential field has both a value and reference")
			}
			refs[field] = ref
		}
		selected.Connectors = append(selected.Connectors, connector.Options{Executable: relative(base, impl.Executable), Args: append([]string{}, in.Args...), ExpectedName: impl.ExpectedName, InstanceID: id, Settings: settings, Required: impl.Categories, SecretRefs: refs})
	}
	if selected.DefaultSource != "" {
		found := false
		for _, o := range selected.Connectors {
			if o.InstanceID == selected.DefaultSource && o.Required["source"] == 1 {
				found = true
			}
		}
		if !found {
			return Selection{}, errors.New("default source is not an active Source instance")
		}
	}
	seenProviders := map[string]bool{}
	for _, id := range r.Daemon.MetadataProviders {
		found := false
		for _, o := range selected.Connectors {
			if o.InstanceID == id && o.Required["metadata"] == 1 {
				found = true
			}
		}
		if !found || seenProviders[id] || len(r.Daemon.MetadataProviders) > 8 {
			return Selection{}, errors.New("invalid metadata provider selection")
		}
		seenProviders[id] = true
	}
	selected.MetadataProviders = append([]string(nil), r.Daemon.MetadataProviders...)
	return selected, nil
}

// ParseInstanceFiles is used by the first-party TOML ConfigLang, not by the
// daemon. Plugins receive canonical values rather than parsing file formats.
func ParseInstanceFiles(r *Response, base string) error {
	for id, in := range r.Registry.Instances {
		if in.Config == "" {
			continue
		}
		if r.Registry.Implementations[in.Implementation].Kind != "connector" {
			return errors.New("settings require connector registration")
		}
		path := relative(base, in.Config)
		info, e := os.Lstat(path)
		if e != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
			return errors.New("instance settings must be a regular 0600 file")
		}
		data, e := Read(path)
		if e != nil {
			return errors.New("cannot read instance settings")
		}
		var values map[string]any
		if e := TOML(data, &values); e != nil {
			return e
		}
		if values == nil {
			values = map[string]any{}
		}
		in.Settings, e = json.Marshal(values)
		if e != nil {
			return errors.New("instance settings are not portable")
		}
		r.Registry.Instances[id] = in
	}
	return nil
}

// Reject duplicate keys before typed decoding so last-value-wins cannot hide mistakes.
func uniqueJSON(d *json.Decoder) error {
	token, err := d.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return err
			}
			s, ok := key.(string)
			if !ok || seen[s] {
				return errors.New("duplicate key")
			}
			seen[s] = true
			if err := uniqueJSON(d); err != nil {
				return err
			}
		}
	case '[':
		for d.More() {
			if err := uniqueJSON(d); err != nil {
				return err
			}
		}
	default:
		return errors.New("unexpected delimiter")
	}
	_, err = d.Token()
	return err
}

// DefaultState selects a private per-user queue-state directory.
func DefaultState() (string, error) {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, e := os.UserHomeDir()
		if e != nil {
			return "", e
		}
		base = filepath.Join(home, ".local", "state")
	}
	if !filepath.IsAbs(base) {
		return "", errors.New("XDG_STATE_HOME must be absolute")
	}
	return filepath.Join(base, "dfmpd", "queue.json"), nil
}
