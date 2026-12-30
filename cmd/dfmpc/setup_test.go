// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	sdk "github.com/dfmpd/dfmpd-sdk/setup"
	"github.com/dfmpd/dfmpd/internal/setup"
)

func testSetupUI(t *testing.T, input string, applied bool) (setupUI, *setup.Add, *bytes.Buffer, *bytes.Buffer, *int) {
	t.Helper()
	var out, prompts bytes.Buffer
	var request setup.Add
	calls := 0
	schema := sdk.Descriptor{Version: 1, Name: "fixture", Label: "Fixture", Forms: []sdk.Form{{ID: "password", Label: "Password", Fields: []sdk.Field{{Name: "server", Label: "Server URL", Type: "url", Required: true}, {Name: "username", Label: "Username", Type: "text", Required: true}, {Name: "password", Label: "Password", Type: "secret", Required: true}}}}}
	u := setupUI{in: strings.NewReader(input), out: &out, prompts: &prompts, language: "ja", secret: func(context.Context, string) (string, error) { return "PRIVATE_VALUE", nil }}
	u.call = func(_ context.Context, method string, p, result any) error {
		var v any
		switch method {
		case "setup.status":
			v = setup.Status{Revision: "revision", Implementations: []setup.Implementation{{ID: "library", Name: "fixture"}}, Instances: []string{"speaker"}, MetadataProviders: []string{"file-info"}}
		case "setup.describe":
			v = setup.Description{Revision: "revision", Schema: schema}
		case "setup.add":
			calls++
			request = p.(setup.Add)
			v = setup.Result{Saved: true, Applied: applied, InstanceID: request.InstanceID, Recovery: "inspect"}
		default:
			return errors.New("unexpected method")
		}
		data, _ := json.Marshal(v)
		return json.Unmarshal(data, result)
	}
	return u, &request, &out, &prompts, &calls
}
func TestSetupInlineAndWizardShareContract(t *testing.T) {
	u, inline, out, prompts, calls := testSetupUI(t, "PRIVATE_VALUE\n", true)
	args := []string{"add", "library", "--id", "home", "--set", "server=https://music.invalid", "--set", "username=user", "--secret-stdin", "password", "--default", "--metadata-provider", "file-info"}
	if e := u.run(t.Context(), args, true); e != nil {
		t.Fatal(e)
	}
	if *calls != 1 || inline.Secrets["password"] != "PRIVATE_VALUE" || inline.Settings["username"] != "user" || prompts.Len() != 0 || strings.Contains(out.String(), "PRIVATE_VALUE") {
		t.Fatal("bad inline behavior")
	}
	// implementation, instance ID, server, username, default, provider, confirmation
	wizard, wizardRequest, wout, wlog, wcalls := testSetupUI(t, "\n\nhttps://music.invalid\nuser\ny\nfile-info\ny\n", true)
	if e := wizard.run(t.Context(), nil, false); e != nil {
		t.Fatal(e)
	}
	a, _ := json.Marshal(inline)
	b, _ := json.Marshal(wizardRequest)
	if string(a) != string(b) || *wcalls != 1 {
		t.Fatal("wizard and inline diverged")
	}
	if strings.Contains(wout.String()+wlog.String(), "PRIVATE_VALUE") {
		t.Fatal("wizard disclosed secret")
	}
	if !strings.Contains(wlog.String(), "実行しますか") {
		t.Fatal("Japanese prompts missing")
	}
}
func TestSetupRejectsUnsafeAndMissingInputs(t *testing.T) {
	for _, args := range [][]string{
		{"add", "library", "--id", "home", "--set", "password=PRIVATE_VALUE"},
		{"add", "library", "--id", "home", "--set", "unknown=PRIVATE_VALUE"},
		{"add", "library", "--id", "home", "--set", "server=https://music.invalid", "--set", "username=user"},
		{"add", "library", "--id", "speaker"},
		{"add", "library", "--id", "home", "--password", "PRIVATE_VALUE"},
		{"add", "library", "--id", "home", "--secret-stdin", "server"},
		{"add", "library", "--id", "home", "--id", "other"},
		{"add", "library", "--id", "home", "--set", "server=x", "--set", "server=y"},
	} {
		u, _, out, prompts, calls := testSetupUI(t, "PRIVATE_VALUE\n", true)
		e := u.run(t.Context(), args, true)
		if e == nil || *calls != 0 || strings.Contains(e.Error()+out.String()+prompts.String(), "PRIVATE_VALUE") {
			t.Fatal("unsafe input accepted or disclosed", e)
		}
	}
}
func TestSetupCanceledAndPartialResult(t *testing.T) {
	u, _, _, _, calls := testSetupUI(t, "\n\nhttps://music.invalid\nuser\ny\n\nn\n", true)
	if e := u.run(t.Context(), nil, false); e == nil || *calls != 0 {
		t.Fatal("canceled wizard mutated")
	}
	u, _, out, _, calls := testSetupUI(t, "PRIVATE_VALUE\n", false)
	e := u.run(t.Context(), []string{"add", "library", "--id=home", "--set=server=https://music.invalid", "--set=username=user", "--secret-stdin=password"}, true)
	if e == nil || *calls != 1 || !strings.Contains(out.String(), `"saved":true`) || !strings.Contains(out.String(), `"applied":false`) {
		t.Fatal("partial success hidden", e)
	}
}

func TestSetupHumanOutputPreservesPartialSuccess(t *testing.T) {
	u, _, out, _, calls := testSetupUI(t, "PRIVATE_VALUE\n", false)
	e := u.run(t.Context(), []string{"add", "library", "--id", "home", "--set", "server=https://music.invalid", "--set", "username=user", "--secret-stdin", "password"}, false)
	if e == nil || *calls != 1 || json.Valid(out.Bytes()) || !strings.Contains(out.String(), "設定保存: はい") || !strings.Contains(out.String(), "稼働環境への反映: いいえ") || strings.Contains(out.String(), "PRIVATE_VALUE") {
		t.Fatal("human partial outcome hidden or disclosed", e, out.String())
	}
}
