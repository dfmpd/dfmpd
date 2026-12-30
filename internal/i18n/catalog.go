// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package i18n translates client presentation only. Protocol keys, identifiers
// and provider text remain untouched; no daemon-global locale is introduced.
package i18n

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/dfmpd/dfmpd-sdk/control"
)

type Catalog struct{ Language string }

func language(value string) string {
	value = strings.ToLower(strings.Split(strings.Split(value, ".")[0], "@")[0])
	value = strings.ReplaceAll(value, "_", "-")
	if value == "ja" || strings.HasPrefix(value, "ja-") {
		return "ja"
	}
	if value == "en" || strings.HasPrefix(value, "en-") || value == "c" || value == "posix" {
		return "en"
	}
	return ""
}
func Resolve(explicit string, getenv func(string) string) (Catalog, error) {
	if explicit != "" {
		if l := language(explicit); l != "" {
			return Catalog{l}, nil
		}
		return Catalog{"en"}, MessageError("error.language")
	}
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if value := getenv(key); value != "" {
			l := language(value)
			if l == "" {
				l = "en"
			}
			return Catalog{l}, nil
		}
	}
	return Catalog{"en"}, nil
}

type MessageError string

func (e MessageError) Error() string { return (Catalog{"en"}).Text(string(e)) }

// QueuedError preserves the successful first mutation of a compound CLI action.
type QueuedError struct{ Cause error }

func (e *QueuedError) Error() string {
	return "items were queued; playback failed (not retried): " + e.Cause.Error()
}
func (e *QueuedError) Unwrap() error { return e.Cause }

var messages = map[string][2]string{
	"error.help_topic":      {"unknown help topic; use dfmpc --help", "ヘルプ対象のコマンドが見つかりません。dfmpc --help を確認してください"},
	"error.queue_empty":     {"queue is empty; add tracks with dfmpc queue add FILE or dfmpc queue add INSTANCE ITEM", "キューが空です。dfmpc queue add FILE または dfmpc queue add INSTANCE ITEM で曲を追加してください"},
	"error.chapter_number":  {"chapter number must be >= 1", "チャプター番号は1以上で指定してください"},
	"error.chapter_range":   {"chapter number out of range", "チャプター番号が範囲外です"},
	"error.no_current_item": {"no current track", "現在の曲がありません"},
	"error.no_chapters":     {"chapters are empty or unavailable", "利用できるチャプターがありません"},
	"source":                {"Source", "ソース"}, "entry": {"Queue entry", "キュー項目"}, "position": {"Position", "位置"}, "volume": {"Volume", "音量"}, "transition": {"Transition", "処理"}, "reason": {"Reason", "停止理由"},
	"no_track": {"(no selected track)", "（選択曲なし）"}, "direct": {"(direct playback)", "（直接再生）"},
	"state.idle": {"idle", "停止中"}, "state.loading": {"loading", "読み込み中"}, "state.playing": {"playing", "再生中"}, "state.paused": {"paused", "一時停止中"}, "state.failed": {"failed", "障害"},
	"transition.resolving": {"resolving", "音源を解決中"}, "transition.advancing": {"advancing", "次曲へ移動中"}, "transition.loading": {"loading", "読み込み中"}, "transition.stopping": {"stopping", "停止処理中"},
	"reason.stopped": {"stopped", "停止"}, "reason.ended": {"ended", "再生終了"}, "reason.failed": {"failed", "障害"}, "reason.unknown": {"unknown", "結果不明"},
	"error.language":  {"unsupported language; use ja or en", "未対応の言語です。ja または en を指定してください"},
	"error.command":   {"invalid command; use dfmpc --help", "コマンドが正しくありません。dfmpc --help を確認してください"},
	"error.deadline":  {"request timed out; operation outcome may be unknown", "要求が期限切れになりました。操作は実行済みの可能性があります。状態を確認してください"},
	"error.canceled":  {"request canceled; operation outcome may be unknown", "要求を中断しました。操作は実行済みの可能性があります。状態を確認してください"},
	"error.transport": {"daemon communication failed; inspect dfmpc doctor", "Daemonと通信できません。dfmpc doctor を確認してください。変更操作は再送せず、状態を確認してください"},
	"error.operation": {"operation failed", "操作に失敗しました"},
	"error.not_found": {"item not found", "項目が見つかりません"}, "error.unsupported": {"operation unsupported", "未対応の操作です"},
	"error.unsupported_state": {"operation unavailable in the current state", "現在の状態では実行できません"}, "error.unauthorized": {"authentication or permission denied", "認証またはアクセス権限を確認してください"},
	"error.unavailable": {"backend unavailable", "バックエンドを利用できません"}, "error.closed": {"backend session closed", "バックエンドのセッションが終了しています"},
	"error.invalid_input": {"invalid input", "入力が正しくありません"}, "error.revision_conflict": {"queue changed; refresh before editing", "キューが変更されています。再取得してから編集してください"},
	"error.stale_state":    {"state changed; refresh before operating", "対象の状態が変更されています。再取得してから操作してください"},
	"error.queue_boundary": {"no adjacent entry", "隣接するキュー項目がありません"}, "error.queue_full": {"queue capacity reached", "キューの上限に達しています"},
	"error.outcome_unknown": {"previous operation outcome unknown", "前の操作の結果が不明です。明示的な再生または停止で状態を確認してください"},
	"error.entry_in_use":    {"entry is still referenced by an uncertain operation", "結果不明の操作がこの項目を参照しています"}, "error.instance_in_use": {"account instance still in use", "キューまたは現在曲がこのインスタンスを参照しています"},
	"error.source_unavailable": {"source unavailable", "ソースを利用できません"}, "error.resolve_failed": {"source resolution failed", "音源を解決できませんでした"}, "error.no_selection": {"no queue entry selected", "キュー項目が選択されていません"},
	"error.credential_missing":              {"credential not configured", "資格情報が登録されていません"},
	"error.credential_locked":               {"OS keyring is locked", "OSのキーリングがロックされています。解除後にreloadしてください"},
	"error.credential_unavailable":          {"OS credential service unavailable", "OSの資格情報サービスを利用できません"},
	"error.credential_denied":               {"credential access denied", "資格情報へのアクセスが拒否されました"},
	"error.credential_interaction_required": {"set up the OS keyring interactively first", "OSのキーリングを対話操作で設定してください"},
	"error.credential_conflict":             {"credential binding conflict", "資格情報の参照が競合しています"},
	"error.credential_invalid_input":        {"invalid credential input", "資格情報の入力が正しくありません"},
	"doctor.header":                         {"Daemon: %t\nSocket: %s\nPlayback: %s\nConnectors: %d/%d healthy\n", "Daemon接続: %t\nソケット: %s\nPlayback: %s\nコネクタ: %d/%d 正常\n"},
	"doctor.state":                          {"cannot read player state", "再生状態を取得できません"},
	"doctor.uncertain":                      {"inspect daemon logs; explicit play or stop is needed after an unknown outcome", "Daemonのログを確認してください。結果不明の操作後は明示的な再生または停止が必要です"},
	"doctor.connectors":                     {"inspect instances and trusted configuration; reconnect explicitly with dfmpc reload", "インスタンスと設定を確認し、dfmpc reload で明示的に再接続してください"},
	"doctor.unavailable":                    {"daemon unavailable; start it with systemctl --user start dfmpd.service", "Daemonを利用できません。systemctl --user start dfmpd.service を確認してください"},
	"doctor.player_state":                   {"player state unavailable", "再生状態を取得できません"},
	"doctor.playback_failed":                {"playback unavailable or state uncertain", "Playbackを利用できないか、状態が不明です"},
	"doctor.connector_state":                {"connector state unavailable", "コネクタの状態を取得できません"},
	"doctor.connector_failed":               {"some connectors are unavailable", "利用できないコネクタがあります"},
	"queued.play_failed":                    {"items were queued; playback failed (not retried)", "キューへの追加は完了しました。再生に失敗しました（再送していません）"},
	"help.intro":                            {"DFMPD client (never starts the daemon). Display language: --lang en|ja; machine output: --json.", "DFMPDクライアント（Daemonを起動しません）。表示言語: --lang ja|en、機械向け出力: --json。"},
}

func (c Catalog) Text(key string) string {
	pair, ok := messages[key]
	if !ok {
		return key
	}
	if c.Language == "ja" {
		return pair[1]
	}
	return pair[0]
}
func (c Catalog) Code(prefix, value string) string {
	if _, ok := messages[prefix+"."+value]; ok {
		return c.Text(prefix + "." + value)
	}
	return value
}

type localized struct {
	message string
	cause   error
}

func (e *localized) Error() string { return e.message }
func (e *localized) Unwrap() error { return e.cause }

func (c Catalog) Error(err error) error {
	if err == nil || c.Language != "ja" {
		return err
	}
	key := ""
	var message MessageError
	var rpc *control.RPCError
	var network *net.OpError
	var queued *QueuedError
	if errors.As(err, &queued) {
		return &localized{message: c.Text("queued.play_failed") + ": " + c.Error(queued.Cause).Error(), cause: err}
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		key = "error.deadline"
	case errors.Is(err, context.Canceled):
		key = "error.canceled"
	case errors.As(err, &message):
		key = string(message)
	case errors.As(err, &rpc):
		var data struct {
			Kind string `json:"kind"`
		}
		_ = json.Unmarshal(rpc.Data, &data)
		key = "error." + data.Kind
		if data.Kind == "timed_out" {
			key = "error.deadline"
		}
		if _, ok := messages[key]; !ok {
			key = "error.operation"
		}
	case errors.As(err, &network):
		key = "error.transport"
	}
	if key == "" {
		return err
	}
	text := c.Text(key)
	if rpc != nil {
		text = fmt.Sprintf("%s (RPC %d)", text, rpc.Code)
	}
	return &localized{message: text, cause: err}
}
