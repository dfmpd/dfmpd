// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/pelletier/go-toml/v2"
)

// RenderRequest/Rendered are an optional ConfigLang extension. The host never
// assumes the selected language when saving settings. Names are logical files
// below a new, host-owned snapshot; the parser never writes arbitrary paths.
type RenderRequest struct {
	Version   int      `json:"version"`
	Operation string   `json:"operation"`
	Model     Response `json:"model"`
}
type Rendered struct {
	Version int               `json:"version"`
	Files   map[string][]byte `json:"files"`
	Plugins string            `json:"plugins"`
	Daemon  string            `json:"daemon"`
}

// RenderTOML runs in the TOML ConfigLang executable only.
func RenderTOML(req RenderRequest) (Rendered, error) {
	out := Rendered{Version: Version, Files: map[string][]byte{}, Plugins: "plugins.toml", Daemon: "dfmpd.toml"}
	if req.Version != Version || req.Operation != "render" || req.Model.Version != Version || req.Model.Registry.Instances == nil || req.Model.Registry.Implementations == nil {
		return out, errors.New("unsupported ConfigLang operation")
	}
	r := req.Model
	ids := []string{}
	for id := range r.Registry.Instances {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for i, id := range ids {
		in := r.Registry.Instances[id]
		if len(in.Settings) > 0 {
			var settings map[string]any
			// Decode normal JSON for portable TOML primitive types. Current connectors
			// use strings, booleans and numbers; reject non-finite/non-TOML values.
			if decodePortable(in.Settings, &settings) != nil || settings == nil {
				return out, errors.New("invalid settings")
			}
			data, e := encodeTOML(settings)
			if e != nil {
				return out, errors.New("cannot render settings")
			}
			file := fmt.Sprintf("instance-%d.toml", i)
			out.Files[file] = data
			in.Config = file
		} else {
			in.Config = ""
		}
		in.Settings = nil
		r.Registry.Instances[id] = in
	}
	var e error
	out.Files[out.Plugins], e = encodeTOML(r.Registry)
	if e != nil {
		return out, errors.New("cannot render registry")
	}
	out.Files[out.Daemon], e = encodeTOML(r.Daemon)
	if e != nil {
		return out, errors.New("cannot render daemon")
	}
	for name, data := range out.Files {
		if filepath.Base(name) != name || len(data) > MaxSize {
			return out, errors.New("invalid rendered file")
		}
	}
	return out, nil
}

func decodePortable(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	return d.Decode(v)
}

// EncodeBootstrap only encodes the fixed bootstrap, never a user's ConfigLang.
func EncodeBootstrap(b Boot) ([]byte, error) { return encodeTOML(b) }
func encodeTOML(v any) ([]byte, error) {
	data, e := json.Marshal(v)
	if e != nil {
		return nil, e
	}
	var obj any
	if e = decodePortable(data, &obj); e != nil {
		return nil, e
	}
	var convert func(any) (any, error)
	convert = func(v any) (any, error) {
		switch x := v.(type) {
		case json.Number:
			if n, e := strconv.ParseInt(string(x), 10, 64); e == nil {
				return n, nil
			}
			return strconv.ParseFloat(string(x), 64)
		case map[string]any:
			for k, v := range x {
				n, e := convert(v)
				if e != nil {
					return nil, e
				}
				x[k] = n
			}
			return x, nil
		case []any:
			for i, v := range x {
				n, e := convert(v)
				if e != nil {
					return nil, e
				}
				x[i] = n
			}
			return x, nil
		default:
			return x, nil
		}
	}
	obj, e = convert(obj)
	if e != nil {
		return nil, errors.New("non-portable configuration value")
	}
	return toml.Marshal(obj)
}
