// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode"

	"github.com/dfmpd/dfmpd/internal/core"
	"github.com/dfmpd/dfmpd/internal/i18n"
)

// writeResult owns presentation only. JSON preserves protocol keys and values;
// human output never performs extra RPCs or retries a successful mutation.
func writeResult(out io.Writer, method string, value any, asJSON bool, catalog i18n.Catalog) error {
	if asJSON {
		return json.NewEncoder(out).Encode(value)
	}
	data, e := json.Marshal(value)
	if e != nil {
		return e
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var result any
	if e = d.Decode(&result); e != nil {
		return e
	}
	p := humanOutput{catalog: catalog}
	switch method {
	case "player.state", "player.changed":
		var state core.Snapshot
		if e = json.Unmarshal(data, &state); e != nil {
			return e
		}
		if state.Current != nil {
			state.Current.Metadata.Title = terminalText(state.Current.Metadata.Title)
			state.Current.Identity.SourceID = terminalText(state.Current.Identity.SourceID)
			state.Current.Identity.ItemID = terminalText(state.Current.Identity.ItemID)
			state.Current.EntryID = terminalText(state.Current.EntryID)
		}
		if method == "player.changed" {
			title := catalog.Text("no_track")
			if state.Current != nil {
				title = state.Current.Metadata.Title
				if title == "" {
					title = state.Current.Identity.ItemID
				}
			} else if state.SessionActive {
				title = catalog.Text("direct")
			}
			position, duration := "—", "—"
			if state.Position != nil {
				position = clockValue(*state.Position)
			}
			if state.Duration != nil {
				duration = clockValue(*state.Duration)
			}
			p.line("%s  %s  %s  %s / %s", state.ObservedAt.Format("15:04:05"), terminalText(catalog.Code("state", string(state.State))), title, position, duration)
			if state.Transition != "" {
				p.field("transition", state.Transition)
			}
			if state.StopReason != "" {
				p.field("stop_reason", state.StopReason)
			}
			if state.Outcome == "unknown" {
				p.field("outcome", state.Outcome)
			}
			break
		}
		// Render into a buffer so every write error reaches the caller. Strip control
		// sequences in provider text even when the snapshot is displayed live.
		var text bytes.Buffer
		if e = printStateLocale(&text, state, catalog); e != nil {
			return e
		}
		for _, line := range strings.Split(strings.TrimSuffix(text.String(), "\n"), "\n") {
			p.line("%s", terminalText(line))
		}
	case "source.search", "source.browse", "source.children":
		p.sourcePage(object(result))
	case "source.list", "connector.list":
		p.instances(array(result))
	case "player.instances":
		rows := [][]string{}
		for _, item := range array(result) {
			v := object(item)
			rows = append(rows, []string{scalar(v["instance_id"]), scalar(v["state"])})
		}
		p.table([]string{p.label("instance_id"), p.label("state")}, rows)
	case "source.import":
		p.sourcePage(map[string]any{"items": []any{result}})
	case "media.chapters":
		p.chapters(object(result))
	case "media.lyrics":
		p.lyrics(object(result))
	default:
		v := object(result)
		if _, ok := v["entries"]; ok && strings.HasPrefix(method, "queue.") {
			p.queue(v)
		} else {
			p.tree(result, "")
		}
	}
	n, e := io.WriteString(out, p.String())
	if e == nil && n != p.Len() {
		return io.ErrShortWrite
	}
	return e
}

type humanOutput struct {
	strings.Builder
	catalog i18n.Catalog
}

func (p *humanOutput) label(key string) string {
	if pair, ok := outputLabels[key]; ok {
		if p.catalog.Language == "ja" {
			return pair[1]
		}
		return pair[0]
	}
	runes := []rune(strings.ReplaceAll(key, "_", " "))
	if len(runes) > 0 {
		runes[0] = unicode.ToUpper(runes[0])
	}
	return terminalText(string(runes))
}
func (p *humanOutput) line(format string, args ...any) { fmt.Fprintf(&p.Builder, format+"\n", args...) }
func (p *humanOutput) yes(value bool) string {
	if value {
		return p.label("yes")
	}
	return p.label("no")
}
func (p *humanOutput) text(value any) string {
	if value == nil {
		return "—"
	}
	if v, ok := value.(bool); ok {
		return p.yes(v)
	}
	if v, ok := value.([]any); ok {
		items := []string{}
		for _, item := range v {
			items = append(items, p.text(item))
		}
		if len(items) == 0 {
			return "—"
		}
		return strings.Join(items, ", ")
	}
	return terminalText(scalar(value))
}
func (p *humanOutput) field(key string, value any) { p.line("%s: %s", p.label(key), p.text(value)) }
func (p *humanOutput) table(headers []string, rows [][]string) {
	if len(rows) == 0 {
		p.line("%s", p.label("empty"))
		return
	}
	w := tabwriter.NewWriter(&p.Builder, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, strings.Join(headers, "\t"))
	for _, row := range rows {
		safe := make([]string, len(row))
		for i, s := range row {
			safe[i] = terminalText(s)
		}
		fmt.Fprintln(w, strings.Join(safe, "\t"))
	}
	_ = w.Flush() // strings.Builder cannot fail; outer writeResult propagates I/O errors.
}
func (p *humanOutput) sourcePage(v map[string]any) {
	rows := [][]string{}
	for _, item := range array(v["items"]) {
		item := object(item)
		ref, meta := object(item["reference"]), object(item["metadata"])
		rows = append(rows, []string{scalar(ref["kind"]), scalar(ref["instance_id"]), scalar(ref["id"]), scalar(meta["title"]), p.text(meta["artists"]), scalar(meta["album"]), clockValue(meta["duration_seconds"])})
	}
	p.table([]string{p.label("kind"), p.label("source"), "ID", p.label("title"), p.label("artists"), p.label("album"), p.label("duration_seconds")}, rows)
	p.page(v)
}
func (p *humanOutput) page(v map[string]any) {
	if total, ok := v["total"]; ok {
		p.field("total", total)
	}
	if offset, ok := v["offset"]; ok {
		p.field("offset", offset)
	}
	if next := v["next_offset"]; next != nil {
		p.line("%s: --offset %s", p.label("next_page"), p.text(next))
	}
}
func (p *humanOutput) queue(v map[string]any) {
	rows := [][]string{}
	for _, entry := range array(v["entries"]) {
		entry := object(entry)
		identity := object(entry["identity"])
		id := scalar(entry["entry_id"])
		mark := ""
		if id == scalar(v["selected_entry_id"]) {
			mark = p.label("selected")
		}
		if id == scalar(v["attempted_entry_id"]) && scalar(v["outcome"]) == "unknown" {
			mark = p.label("outcome_unknown")
		}
		rows = append(rows, []string{id, scalar(identity["source_id"]), scalar(identity["item_id"]), mark})
	}
	p.table([]string{"ID", p.label("source"), p.label("item_id"), p.label("selection")}, rows)
	for _, key := range []string{"added_entry_ids", "selected_entry_id", "attempted_entry_id", "outcome", "repeat", "shuffle"} {
		if value, ok := v[key]; ok {
			p.field(key, value)
		}
	}
	p.page(v)
}
func (p *humanOutput) instances(items []any) {
	rows := [][]string{}
	for _, item := range items {
		v := object(item)
		categories := object(v["categories"])
		if len(categories) == 0 {
			categories = object(v["configured_categories"])
		}
		names := keys(categories)
		health := p.label("unavailable")
		if v["healthy"] == true {
			health = p.label("healthy")
		}
		selected := ""
		if v["selected"] == true {
			selected = p.label("selected")
		}
		rows = append(rows, []string{scalar(v["id"]), scalar(v["name"]), health, strings.Join(names, ", "), selected, scalar(v["error"])})
	}
	p.table([]string{"ID", p.label("name"), p.label("state"), p.label("categories"), p.label("selection"), p.label("error")}, rows)
}
func (p *humanOutput) chapters(v map[string]any) {
	for _, key := range []string{"state", "subject", "provider_instance"} {
		if value, ok := v[key]; ok {
			if key == "subject" {
				p.line("%s: %s", p.label(key), p.reference(object(value)))
			} else {
				p.field(key, value)
			}
		}
	}
	rows := [][]string{}
	for i, item := range array(v["chapters"]) {
		c := object(item)
		rows = append(rows, []string{strconv.Itoa(i + 1), clockValue(c["start_seconds"]), clockValue(c["end_seconds"]), scalar(c["title"])})
	}
	p.table([]string{"#", p.label("start_seconds"), p.label("end_seconds"), p.label("title")}, rows)
}
func (p *humanOutput) reference(v map[string]any) string {
	return terminalText(strings.Join([]string{scalar(v["instance_id"]), scalar(v["kind"]), scalar(v["id"])}, " / "))
}
func (p *humanOutput) lyrics(v map[string]any) {
	if subject, ok := v["subject"]; ok {
		p.line("%s: %s", p.label("subject"), p.reference(object(subject)))
	}
	layers := array(v["layers"])
	if len(layers) == 0 {
		p.line("%s", p.label("empty"))
		return
	}
	for _, item := range layers {
		layer := object(item)
		p.line("\n%s: %s  %s: %s", p.label("kind"), p.text(layer["kind"]), p.label("language"), p.text(layer["language"]))
		p.field("synced", layer["synced"])
		if offset, ok := layer["offset_ms"]; ok {
			p.field("offset_ms", offset)
		}
		for _, agent := range array(layer["agents"]) {
			p.tree(agent, "  ")
		}
		lines := array(layer["cue_lines"])
		if len(lines) == 0 {
			lines = array(layer["lines"])
		}
		for _, item := range lines {
			line := object(item)
			prefix := ""
			if start := line["start"]; start != nil {
				prefix = "[" + millisecondClock(start) + "] "
			}
			if agent := scalar(line["agent"]); agent != "" {
				prefix += agent + ": "
			}
			// Keep multiline text readable, escaping terminal control sequences per line.
			for _, text := range strings.Split(scalar(line["value"]), "\n") {
				p.line("%s%s", terminalText(prefix), terminalText(text))
			}
		}
	}
}

// tree is a deterministic, non-JSON fallback for details and evolving extension
// fields. It preserves false/zero and saved-versus-applied outcomes explicitly.
func (p *humanOutput) tree(value any, indent string) {
	switch v := value.(type) {
	case map[string]any:
		if len(v) == 0 {
			p.line("%s%s", indent, p.label("empty"))
			return
		}
		for _, key := range orderedKeys(v) {
			child := v[key]
			if key == "accepted" && len(v) == 1 {
				if child == true {
					p.line("%s%s", indent, p.label("accepted_message"))
				} else {
					p.line("%s%s", indent, p.label("not_accepted_message"))
				}
				continue
			}
			switch child.(type) {
			case map[string]any:
				p.line("%s%s:", indent, p.label(key))
				p.tree(child, indent+"  ")
			case []any:
				items := array(child)
				complex := false
				for _, item := range items {
					switch item.(type) {
					case map[string]any, []any:
						complex = true
					}
				}
				if complex {
					p.line("%s%s:", indent, p.label(key))
					p.tree(child, indent+"  ")
				} else {
					p.line("%s%s: %s", indent, p.label(key), p.text(child))
				}
			default:
				p.line("%s%s: %s", indent, p.label(key), p.text(child))
			}
		}
	case []any:
		if len(v) == 0 {
			p.line("%s%s", indent, p.label("empty"))
			return
		}
		for i, item := range v {
			p.line("%s%d.", indent, i+1)
			p.tree(item, indent+"  ")
		}
	default:
		p.line("%s%s", indent, p.text(value))
	}
}
func object(v any) map[string]any { m, _ := v.(map[string]any); return m }
func array(v any) []any           { s, _ := v.([]any); return s }
func scalar(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
func keys(v map[string]any) []string {
	out := make([]string, 0, len(v))
	for key := range v {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}
func orderedKeys(v map[string]any) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, key := range []string{"instance_id", "id", "title", "artists", "album", "duration_seconds", "saved", "applied", "cleanup_pending", "recovery", "state", "subject", "document", "revision"} {
		if _, ok := v[key]; ok {
			out = append(out, key)
			seen[key] = true
		}
	}
	for _, key := range keys(v) {
		if !seen[key] {
			out = append(out, key)
		}
	}
	return out
}
func terminalText(s string) string {
	var out strings.Builder
	for _, r := range s {
		switch r {
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		default:
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				fmt.Fprintf(&out, `\u%04x`, r)
			} else {
				out.WriteRune(r)
			}
		}
	}
	return out.String()
}
func clockValue(v any) string {
	if v == nil {
		return "—"
	}
	seconds, e := strconv.ParseFloat(scalar(v), 64)
	if e != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 || seconds > 1e12 {
		return terminalText(scalar(v))
	}
	return clockSeconds(seconds)
}
func millisecondClock(v any) string {
	n, e := strconv.ParseFloat(scalar(v), 64)
	if e != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > 1e15 {
		return terminalText(scalar(v))
	}
	return clockSeconds(n / 1000)
}
func clockSeconds(seconds float64) string {
	millis := int64(seconds*1000 + 0.5)
	whole := millis / 1000
	text := fmt.Sprintf("%d:%02d", whole/60, whole%60)
	if whole >= 3600 {
		text = fmt.Sprintf("%d:%02d:%02d", whole/3600, whole/60%60, whole%60)
	}
	if millis%1000 != 0 {
		text += strings.TrimRight(fmt.Sprintf(".%03d", millis%1000), "0")
	}
	return text
}

var outputLabels = map[string][2]string{
	"id": {"ID", "ID"}, "api_version": {"API version", "APIバージョン"}, "extensions": {"Extensions", "拡張機能"}, "batch": {"Batch requests", "バッチ要求"}, "queue": {"Queue", "キュー"}, "player": {"Player API", "Player API"}, "subscriptions": {"Event subscriptions", "イベント購読"}, "information": {"Media information", "メディア情報"}, "status": {"Status", "状態"},
	"yes": {"yes", "はい"}, "no": {"no", "いいえ"}, "empty": {"(none)", "（なし）"}, "accepted_message": {"Request accepted.", "要求を受け付けました。"}, "not_accepted_message": {"Request not accepted.", "要求は受け付けられませんでした。"},
	"transition": {"Transition", "処理中"}, "stop_reason": {"Stop reason", "停止理由"}, "source": {"Source", "ソース"}, "instance_id": {"Instance", "インスタンス"}, "title": {"Title", "曲名"}, "artists": {"Artists", "アーティスト"}, "album": {"Album", "アルバム"}, "duration_seconds": {"Duration", "長さ"}, "kind": {"Kind", "種類"}, "name": {"Name", "名前"}, "state": {"State", "状態"}, "selection": {"Selection", "選択"}, "selected": {"selected", "選択中"}, "healthy": {"healthy", "正常"}, "unavailable": {"unavailable", "利用不可"}, "error": {"Error", "エラー"}, "categories": {"Capabilities", "提供機能"},
	"item_id": {"Media ID / path", "音源ID / パス"}, "total": {"Total", "合計"}, "offset": {"Offset", "開始位置"}, "next_page": {"Next page", "次のページ"}, "added_entry_ids": {"Added entries", "追加した項目ID"}, "selected_entry_id": {"Selected entry", "選択した項目ID"}, "attempted_entry_id": {"Attempted entry", "操作対象の項目ID"}, "outcome": {"Operation outcome", "操作結果"}, "outcome_unknown": {"outcome unknown", "操作結果不明"}, "repeat": {"Repeat", "リピート"}, "shuffle": {"Shuffle", "シャッフル"},
	"saved_to": {"Saved to", "保存先"}, "saved": {"Saved", "設定保存"}, "applied": {"Applied", "稼働環境への反映"}, "cleanup_pending": {"Cleanup pending", "後始末が必要"}, "recovery": {"Recovery", "復旧手順"}, "snapshot": {"Saved snapshot", "保存先"}, "revision": {"Revision", "リビジョン"}, "default_source": {"Default Source", "既定のソース"}, "plugins_file": {"Plugin configuration", "プラグイン設定ファイル"}, "daemon_file": {"Daemon configuration", "Daemon設定ファイル"}, "implementations": {"Registered implementations", "登録済み実装"}, "instances": {"Configured instances", "設定済みインスタンス"}, "metadata_providers": {"Supplementary Metadata providers", "Metadata補完プロバイダー"},
	"schema": {"Setup form", "セットアップフォーム"}, "forms": {"Forms", "入力方式"}, "fields": {"Fields", "入力項目"}, "label": {"Label", "表示名"}, "type": {"Type", "型"}, "required": {"Required", "必須"}, "version": {"Version", "バージョン"}, "implementation": {"Implementation", "実装"},
	"subject": {"Media", "音源"}, "document": {"Metadata", "メタデータ"}, "provider_instance": {"Provider", "取得元"}, "providers": {"Providers", "取得元の状態"}, "field_providers": {"Field provenance", "項目ごとの取得元"}, "information_id": {"Information ID", "情報ID"}, "observed_at": {"Observed at", "取得時刻"}, "chapters": {"Chapters", "チャプター"}, "start_seconds": {"Start", "開始"}, "end_seconds": {"End", "終了"}, "credits": {"Credits", "クレジット"}, "role": {"Role", "役割"}, "external_ids": {"External IDs", "外部ID"}, "evaluated": {"Evaluated facets", "確認した情報"},
	"language": {"Language", "言語"}, "synced": {"Timed", "時刻同期"}, "offset_ms": {"Timing offset (ms)", "時刻補正 (ms)"}, "configured": {"Configured", "登録済み"}, "locked": {"Locked", "ロック中"}, "backend": {"Backend", "バックエンド"}, "stored": {"Stored", "保存済み"}, "deleted": {"Deleted", "削除済み"}, "reload_required": {"Reload required", "再読み込みが必要"},
	"position_seconds": {"Position (seconds)", "再生位置 (秒)"}, "volume_percent": {"Volume (%)", "音量 (%)"}, "paused": {"Paused", "一時停止中"}, "idle": {"Idle", "待機中"}, "failure": {"Failure", "障害"}, "message": {"Message", "メッセージ"}, "added": {"Added", "追加"}, "removed": {"Removed", "削除"}, "replaced": {"Reconnected", "再接続"},
}
