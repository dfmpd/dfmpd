// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
)

// Revision covers source bytes (including comments), not only parsed values.
func Revision(path string, b Boot, r Response) (string, error) {
	paths := map[string]bool{path: true, b.Files.Plugins: true, b.Files.Daemon: true}
	for _, in := range r.Registry.Instances {
		if in.Config != "" {
			paths[relative(filepath.Dir(b.Files.Plugins), in.Config)] = true
		}
	}
	names := []string{}
	for p := range paths {
		names = append(names, p)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, p := range names {
		data, e := Read(p)
		if e != nil {
			return "", e
		}
		h.Write([]byte(p))
		h.Write([]byte{0})
		h.Write(data)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func private(path string, dir bool) error {
	s, e := os.Lstat(path)
	if e != nil {
		return errors.New("configuration path is unavailable")
	}
	mode := os.FileMode(0600)
	if dir {
		mode = 0700
	}
	if s.Mode().Perm() != mode || (dir && !s.IsDir()) || (!dir && !s.Mode().IsRegular()) {
		return errors.New("setup requires private regular files (0600) and directories (0700)")
	}
	return nil
}
func writePrivate(path string, data []byte) error {
	if len(data) > MaxSize {
		return errors.New("configuration file too large")
	}
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return errors.New("cannot create configuration snapshot file")
	}
	_, e = f.Write(data)
	if e == nil {
		e = f.Sync()
	}
	return errors.Join(e, f.Close())
}
func syncDir(path string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}

// Snapshot is unpublished until the atomic bootstrap rename. Its previous boot
// and reference manifest allow explicit recovery; automatic garbage collection
// must never delete credentials belonging to an active snapshot.
type Snapshot struct {
	Directory     string
	bootPath      string
	previousBoot  []byte
	newBoot       []byte
	original      Boot
	originalModel Response
	revision      string
	published     bool
}

func (s *Snapshot) Discard() error {
	if s.published {
		return nil
	}
	return os.RemoveAll(s.Directory)
}
func (s *Snapshot) Manifest(v any) error {
	data, e := json.Marshal(v)
	if e != nil {
		return e
	}
	if e := writePrivate(filepath.Join(s.Directory, "credential-refs.json"), data); e != nil {
		return e
	}
	return syncDir(s.Directory)
}

// Prepare delegates syntax to ConfigLang and verifies its complete round trip
// before any credential is written or bootstrap pointer is changed.
func Prepare(ctx context.Context, path string, b Boot, old, model Response, revision string) (snapshot *Snapshot, err error) {
	root := filepath.Dir(path)
	if e := private(root, true); e != nil {
		return nil, e
	}
	if e := private(path, false); e != nil {
		return nil, e
	}
	managed := filepath.Join(root, ".managed")
	if e := os.Mkdir(managed, 0700); e != nil && !os.IsExist(e) {
		return nil, errors.New("cannot create snapshot directory")
	}
	if e := private(managed, true); e != nil {
		return nil, e
	}
	directory, e := os.MkdirTemp(managed, "setup-")
	if e != nil {
		return nil, errors.New("cannot create private snapshot")
	}
	s := &Snapshot{Directory: directory, bootPath: path, original: b, originalModel: old, revision: revision}
	defer func() {
		if err != nil {
			err = errors.Join(err, s.Discard())
		}
	}()
	// Preserve executable and state paths when moving the canonical config.
	for id, impl := range model.Registry.Implementations {
		impl.Executable = relative(filepath.Dir(b.Files.Plugins), impl.Executable)
		model.Registry.Implementations[id] = impl
	}
	if model.Daemon.Queue.StateFile != "" {
		model.Daemon.Queue.StateFile = relative(filepath.Dir(b.Files.Daemon), model.Daemon.Queue.StateFile)
	}
	var rendered Rendered
	if e := Exchange(ctx, b, RenderRequest{Version: Version, Operation: "render", Model: model}, &rendered); e != nil {
		return nil, e
	}
	if rendered.Version != Version || len(rendered.Files) < 2 || len(rendered.Files) > 64 || rendered.Plugins == rendered.Daemon {
		return nil, errors.New("invalid ConfigLang save response")
	}
	for _, name := range []string{rendered.Plugins, rendered.Daemon} {
		if _, ok := rendered.Files[name]; !ok {
			return nil, errors.New("missing rendered configuration")
		}
	}
	for name, data := range rendered.Files {
		if name == "" || name == "." || name == ".." || filepath.Base(name) != name || name == "previous-boot.toml" || name == "credential-refs.json" || name == "boot.toml" {
			return nil, errors.New("invalid ConfigLang save path")
		}
		if e := writePrivate(filepath.Join(directory, name), data); e != nil {
			return nil, e
		}
	}
	next := b
	next.Files.Plugins = filepath.Join(directory, rendered.Plugins)
	next.Files.Daemon = filepath.Join(directory, rendered.Daemon)
	s.newBoot, e = EncodeBootstrap(next)
	if e != nil {
		return nil, errors.New("cannot render bootstrap")
	}
	stageBoot := filepath.Join(directory, "boot.toml")
	if e = writePrivate(stageBoot, s.newBoot); e != nil {
		return nil, e
	}
	_, parsed, e := LoadModel(ctx, stageBoot)
	if e != nil {
		return nil, e
	}
	// The canonical model must survive serialization, including inactive entries.
	normalize := func(r Response) any {
		for id, in := range r.Registry.Instances {
			in.Config = ""
			r.Registry.Instances[id] = in
		}
		data, _ := json.Marshal(r)
		d := json.NewDecoder(bytes.NewReader(data))
		d.UseNumber()
		var v any
		_ = d.Decode(&v)
		return v
	}
	encoded, _ := json.Marshal(model)
	var copied Response
	_ = json.Unmarshal(encoded, &copied)
	if !reflect.DeepEqual(normalize(copied), normalize(parsed)) {
		return nil, errors.New("ConfigLang save changed configuration values")
	}
	if _, e := Load(ctx, stageBoot, Overrides{}); e != nil {
		return nil, e
	}
	s.previousBoot, e = Read(path)
	if e != nil {
		return nil, e
	}
	if e = writePrivate(filepath.Join(directory, "previous-boot.toml"), s.previousBoot); e != nil {
		return nil, e
	}
	if e = syncDir(directory); e != nil {
		return nil, e
	}
	if e = syncDir(managed); e != nil {
		return nil, e
	}
	if e = syncDir(root); e != nil {
		return nil, e
	}
	return s, nil
}

// Publish returns published=true once rename succeeds, even if the subsequent
// directory fsync fails. Callers must retain credentials on that uncertain path.
func (s *Snapshot) Publish(ctx context.Context) (published bool, err error) {
	if e := ctx.Err(); e != nil {
		return false, e
	}
	rev, e := Revision(s.bootPath, s.original, s.originalModel)
	if e != nil || rev != s.revision {
		return false, errors.New("configuration changed; inspect setup status and retry explicitly")
	}
	f, e := os.CreateTemp(filepath.Dir(s.bootPath), ".boot-setup-")
	if e != nil {
		return false, errors.New("cannot stage bootstrap")
	}
	name := f.Name()
	defer os.Remove(name)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(s.newBoot)
	}
	if e == nil {
		e = f.Sync()
	}
	e = errors.Join(e, f.Close())
	if e != nil {
		return false, e
	}
	if e = ctx.Err(); e != nil {
		return false, e
	}
	if e = os.Rename(name, s.bootPath); e != nil {
		return false, errors.New("cannot publish configuration")
	}
	s.published = true
	return true, syncDir(filepath.Dir(s.bootPath))
}
