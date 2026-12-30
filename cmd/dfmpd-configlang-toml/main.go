// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

// dfmpd-configlang-toml parses one bounded request and exits after one response.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dfmpd/dfmpd/internal/config"
	"io"
	"os"
	"path/filepath"
)

func run(in io.Reader, out io.Writer) error {
	data, err := io.ReadAll(io.LimitReader(in, config.MaxSize+1))
	if err != nil {
		return err
	}
	var action struct {
		Operation string `json:"operation"`
	}
	if json.Unmarshal(data, &action) != nil {
		return errors.New("invalid ConfigLang request")
	}
	if action.Operation != "" {
		var req config.RenderRequest
		if e := config.JSON(data, &req); e != nil {
			return e
		}
		rendered, e := config.RenderTOML(req)
		if e != nil {
			return e
		}
		encoded, e := json.Marshal(rendered)
		if e != nil || len(encoded)+1 > config.MaxSize {
			return errors.New("rendered configuration exceeds limit")
		}
		_, e = out.Write(append(encoded, '\n'))
		return e
	}
	var req config.Request
	if err = config.JSON(data, &req); err != nil {
		return err
	}
	if req.Version != config.Version || !filepath.IsAbs(req.Plugins) || !filepath.IsAbs(req.Daemon) {
		return errors.New("invalid ConfigLang request")
	}
	response := config.Response{Version: config.Version}
	for _, item := range []struct {
		path string
		dst  any
	}{{req.Plugins, &response.Registry}, {req.Daemon, &response.Daemon}} {
		data, err := config.Read(item.path)
		if err != nil {
			return err
		}
		if err = config.TOML(data, item.dst); err != nil {
			return err
		}
	}
	if err := config.ParseInstanceFiles(&response, filepath.Dir(req.Plugins)); err != nil {
		return err
	}
	data, err = json.Marshal(response)
	if err != nil {
		return err
	}
	if len(data)+1 > config.MaxSize {
		return errors.New("ConfigLang response exceeds 64 KiB")
	}
	_, err = out.Write(append(data, '\n'))
	return err
}
func main() {
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "ConfigLang takes no arguments")
		os.Exit(2)
	}
	if err := run(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
