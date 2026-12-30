// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/dfmpd/dfmpd/internal/credentials"
	"github.com/dfmpd/dfmpd/internal/i18n"
	"github.com/dfmpd/dfmpd/internal/ipc"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

func readSecret(r io.Reader) (string, error) {
	data, e := io.ReadAll(io.LimitReader(r, credentials.MaxSecret+2))
	if e != nil {
		return "", errors.New("cannot read credential from stdin")
	}
	value := strings.TrimSuffix(string(data), "\n")
	if len(value) != len(data) {
		value = strings.TrimSuffix(value, "\r")
	}
	if value == "" || len(value) > credentials.MaxSecret || !utf8.ValidString(value) {
		return "", &credentials.Error{Code: credentials.Invalid}
	}
	return value, nil
}
func credentialCommand(ctx context.Context, socket string, args []string, input io.Reader, out io.Writer, compact bool, catalog i18n.Catalog) error {
	if len(args) < 3 {
		return errors.New("usage: credential status|delete INSTANCE REF; credential set INSTANCE REF --stdin")
	}
	ref := credentials.Reference{InstanceID: args[1], ID: args[2]}
	if e := ref.Validate(); e != nil {
		return e
	}
	params := map[string]string{"instance_id": ref.InstanceID, "ref": ref.ID}
	method := "credentials." + args[0]
	switch args[0] {
	case "status", "delete":
		if len(args) != 3 {
			return errors.New("unexpected credential argument")
		}
	case "set":
		if len(args) != 4 || args[3] != "--stdin" {
			return errors.New("credential set requires --stdin; never pass passwords as arguments")
		}
		if f, ok := input.(*os.File); ok {
			stop := context.AfterFunc(ctx, func() { _ = f.Close() })
			defer stop()
		}
		value, e := readSecret(input)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e != nil {
			return e
		}
		params["value"] = value
		method = "credentials.write"
	default:
		return errors.New("unknown credential operation")
	}
	var result json.RawMessage
	if e := ipc.Call(ctx, socket, method, params, &result); e != nil {
		return e
	}
	return writeResult(out, method, result, compact, catalog)
}
