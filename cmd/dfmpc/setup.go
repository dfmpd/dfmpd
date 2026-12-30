// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	sdk "github.com/dfmpd/dfmpd-sdk/setup"
	"github.com/dfmpd/dfmpd/internal/credentials"
	"github.com/dfmpd/dfmpd/internal/i18n"
	"github.com/dfmpd/dfmpd/internal/ipc"
	"github.com/dfmpd/dfmpd/internal/setup"
)

type setupUI struct {
	in           io.Reader
	out, prompts io.Writer
	language     string
	call         func(context.Context, string, any, any) error
	secret       func(context.Context, string) (string, error)
}

func (u setupUI) text(en, ja string) string {
	if u.language == "ja" {
		return ja
	}
	return en
}
func setupCommand(ctx context.Context, socket string, args []string, input io.Reader, out, prompts io.Writer, compact bool, catalog i18n.Catalog) error {
	if f, ok := input.(*os.File); ok {
		stop := context.AfterFunc(ctx, func() { _ = f.Close() })
		defer stop()
	}
	u := setupUI{in: input, out: out, prompts: prompts, language: catalog.Language, secret: promptSecret}
	u.call = func(ctx context.Context, method string, p, result any) error {
		return ipc.Call(ctx, socket, method, p, result)
	}
	return u.run(ctx, args, compact)
}
func (u setupUI) run(ctx context.Context, args []string, compact bool) error {
	encode := func(v any) error { return writeResult(u.out, "setup", v, compact, i18n.Catalog{Language: u.language}) }

	var status setup.Status
	if e := u.call(ctx, "setup.status", nil, &status); e != nil {
		return e
	}
	if len(args) == 1 && (args[0] == "status" || args[0] == "list") {
		return encode(status)
	}
	if len(args) == 2 && args[0] == "describe" {
		var d setup.Description
		if e := u.call(ctx, "setup.describe", map[string]string{"implementation_id": args[1]}, &d); e != nil {
			return e
		}
		return encode(d)
	}
	wizard := len(args) == 0
	if compact && wizard {
		return errors.New("setup --json requires add, status or describe; interactive prompts are disabled")
	}
	req := setup.Add{Settings: map[string]string{}, Secrets: map[string]string{}}
	secretStdin := ""
	if !wizard {
		if len(args) < 2 || args[0] != "add" {
			return errors.New("usage: setup [status|describe IMPLEMENTATION|add IMPLEMENTATION --id NAME --set FIELD=VALUE --secret-stdin FIELD --default]")
		}
		req.ImplementationID = args[1]
		for i := 2; i < len(args); i++ {
			key := args[i]
			value := ""
			hasValue := false
			if k, v, ok := strings.Cut(key, "="); ok {
				key, value, hasValue = k, v, true
			}
			if key == "--default" {
				if hasValue {
					return errors.New("--default takes no value")
				}
				req.Default = true
				continue
			}
			if !hasValue {
				i++
				if i >= len(args) {
					return errors.New("setup option requires a value")
				}
				value = args[i]
			}
			switch key {
			case "--id":
				if req.InstanceID != "" {
					return errors.New("duplicate --id")
				}
				req.InstanceID = value
			case "--form":
				if req.FormID != "" {
					return errors.New("duplicate --form")
				}
				req.FormID = value
			case "--set":
				k, v, ok := strings.Cut(value, "=")
				if !ok || k == "" {
					return errors.New("--set requires FIELD=VALUE")
				}
				if _, ok := req.Settings[k]; ok {
					return errors.New("duplicate setup field")
				}
				req.Settings[k] = v
			case "--secret-stdin":
				if secretStdin != "" {
					return errors.New("only one --secret-stdin is supported")
				}
				secretStdin = value
			case "--metadata-provider":
				req.MetadataProviders = append(req.MetadataProviders, value)
			default:
				return errors.New("unknown setup option; passwords must use a hidden prompt or --secret-stdin")
			}
		}
		if !sdk.ValidID(req.InstanceID) {
			return errors.New("--id requires a lowercase instance name (letters, digits, hyphen, underscore)")
		}
	}
	reader := bufio.NewReaderSize(u.in, credentials.MaxSecret+1)
	prompt := func(label, def string) (string, error) {
		fmt.Fprint(u.prompts, label)
		if def != "" {
			fmt.Fprintf(u.prompts, " [%s]", def)
		}
		fmt.Fprint(u.prompts, ": ")
		line, e := reader.ReadSlice('\n')
		if e != nil {
			return "", errors.New("setup input interrupted or too long")
		}
		value := strings.TrimSpace(string(line))
		if value == "" {
			value = def
		}
		return value, nil
	}
	if wizard {
		fmt.Fprintln(u.prompts, u.text("Registered connectors:", "登録済みコネクタ:"))
		for _, impl := range status.Implementations {
			fmt.Fprintf(u.prompts, "  %s (%s)\n", impl.ID, impl.Name)
		}
		def := ""
		if len(status.Implementations) == 1 {
			def = status.Implementations[0].ID
		}
		var e error
		req.ImplementationID, e = prompt(u.text("Implementation", "実装名"), def)
		if e != nil {
			return e
		}
	}
	var description setup.Description
	if e := u.call(ctx, "setup.describe", map[string]string{"implementation_id": req.ImplementationID}, &description); e != nil {
		return e
	}
	if e := description.Schema.Validate(); e != nil {
		return e
	}
	req.Revision = description.Revision
	if wizard {
		var e error
		req.InstanceID, e = prompt(u.text("New instance ID", "新しいインスタンス名"), "home")
		if e != nil {
			return e
		}
	}
	if !sdk.ValidID(req.InstanceID) || req.InstanceID == "local" {
		return errors.New("invalid instance ID")
	}
	for _, id := range status.Instances {
		if id == req.InstanceID {
			return errors.New("instance already exists; choose a new ID")
		}
	}
	if req.FormID == "" {
		req.FormID = description.Schema.Forms[0].ID
		if wizard && len(description.Schema.Forms) > 1 {
			for _, f := range description.Schema.Forms {
				fmt.Fprintf(u.prompts, "  %s (%s)\n", f.ID, f.Label)
			}
			var e error
			req.FormID, e = prompt(u.text("Authentication form", "認証方式"), req.FormID)
			if e != nil {
				return e
			}
		}
	}
	var form *sdk.Form
	for i := range description.Schema.Forms {
		if description.Schema.Forms[i].ID == req.FormID {
			form = &description.Schema.Forms[i]
			break
		}
	}
	if form == nil {
		return errors.New("unknown setup form")
	}
	publicFields := map[string]bool{}
	secretFields := map[string]bool{}
	for _, f := range form.Fields {
		if f.Type == "secret" {
			secretFields[f.Name] = true
		} else {
			publicFields[f.Name] = true
		}
	}
	for k := range req.Settings {
		if !publicFields[k] {
			return errors.New("unknown or secret --set field; secret values must never be passed in arguments")
		}
	}
	if secretStdin != "" && !secretFields[secretStdin] {
		return errors.New("--secret-stdin must name a secret field in the selected form")
	}
	for _, f := range form.Fields {
		if f.Type == "secret" {
			continue
		}
		if _, ok := req.Settings[f.Name]; !ok && wizard {
			v, e := prompt(f.Label, "")
			if e != nil {
				return e
			}
			if v != "" {
				req.Settings[f.Name] = v
			}
		}
		if f.Required && req.Settings[f.Name] == "" {
			return errors.New("required public field missing; use --set FIELD=VALUE")
		}
	}
	if wizard {
		v, e := prompt(u.text("Use as default Source? (y/n)", "既定のSourceにしますか? (y/n)"), "y")
		if e != nil {
			return e
		}
		if v != "y" && v != "n" {
			return errors.New("answer y or n")
		}
		req.Default = v == "y"
		if len(status.MetadataProviders) > 0 {
			fmt.Fprintln(u.prompts, u.text("Optional supplementary Metadata providers:", "追加できるMetadata補完プロバイダー:"))
			for _, id := range status.MetadataProviders {
				fmt.Fprintln(u.prompts, " ", id)
			}
			v, e := prompt(u.text("Provider IDs (comma separated; empty skips)", "追加するID（カンマ区切り、空欄で省略）"), "")
			if e != nil {
				return e
			}
			if v != "" {
				req.MetadataProviders = strings.Split(v, ",")
				for i := range req.MetadataProviders {
					req.MetadataProviders[i] = strings.TrimSpace(req.MetadataProviders[i])
				}
			}
		}
	}
	for _, f := range form.Fields {
		if f.Type != "secret" {
			continue
		}
		if f.Name == secretStdin {
			v, e := readSecret(u.in)
			if e != nil {
				return e
			}
			req.Secrets[f.Name] = v
			continue
		}
		if !f.Required {
			continue
		}
		if compact {
			return errors.New("noninteractive setup requires --secret-stdin for the required secret")
		}
		v, e := u.secret(ctx, f.Label)
		if e != nil {
			return e
		}
		req.Secrets[f.Name] = v
	}
	if _, e := description.Schema.Values(req.FormID, req.Settings, req.Secrets); e != nil {
		return e
	}
	if wizard {
		fmt.Fprintf(u.prompts, u.text("Create %s using %s; validate connection and save to OS keyring.\n", "%s を %s で追加します。接続を確認し、秘密情報をOSキーリングへ保存します。\n"), req.InstanceID, req.ImplementationID)
		v, e := prompt(u.text("Continue? (y/n)", "実行しますか? (y/n)"), "n")
		if e != nil {
			return e
		}
		if v != "y" {
			return errors.New("setup canceled; nothing saved")
		}
	}
	var result setup.Result
	if e := u.call(ctx, "setup.add", req, &result); e != nil {
		return e
	}
	if e := encode(result); e != nil {
		return e
	}
	if !result.Saved || !result.Applied {
		return errors.New("setup incomplete; inspect the reported saved/applied result before retrying")
	}
	return nil
}

type secretOutput struct{ data []byte }

func (b *secretOutput) Write(p []byte) (int, error) {
	if len(b.data)+len(p) > credentials.MaxSecret+2 {
		return 0, errors.New("credential input too long")
	}
	b.data = append(b.data, p...)
	return len(p), nil
}
func promptSecret(ctx context.Context, label string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	// A trusted platform helper owns terminal echo handling. Never read a password
	// using the public line prompt, and never put its value in process arguments.
	cmd := exec.CommandContext(ctx, "systemd-ask-password", "--timeout=90", label+":")
	cmd.Stdin = os.Stdin
	cmd.Stderr = os.Stderr
	cmd.WaitDelay = time.Second
	var output secretOutput
	cmd.Stdout = &output
	if e := cmd.Run(); e != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("hidden secret prompt unavailable; use --secret-stdin")
	}
	return readSecret(strings.NewReader(string(output.data)))
}
