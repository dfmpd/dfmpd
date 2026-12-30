// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/dfmpd/dfmpd/internal/i18n"
)

type helpTopic struct{ usage, en, ja string }

var commandHelp = map[string]helpTopic{
	"doctor":        {"doctor", "Check the existing daemon and show recovery advice.", "Daemonへの接続・状態を確認し、対処方法を表示します。"},
	"status":        {"status", "Show current playback status.", "現在の再生状態を表示します。"},
	"state":         {"state", "Show the current item, playback state and position.", "現在曲・再生状態・再生位置を表示します。"},
	"watch":         {"watch", "Watch timestamped state updates until interrupted. --json emits one snapshot per line.", "中断するまで時刻付き状態を表示します。--json は1行1snapshotです。"},
	"info":          {"info", "Show daemon API capabilities.", "Daemon APIの対応機能を表示します。"},
	"play":          {"play [FILE|URL] | play album|playlist INSTANCE ID", "With no argument, start/resume the selected item. A file or URL plays that input. Use queue play to restart the queue from its first entry.", "省略時は選択曲を再生・再開します。ファイルやURLも指定できます。キュー先頭からの再生は queue play を使います。"},
	"play album":    {"play album INSTANCE ID", "Append an album and play its first added entry.", "アルバムを追加し、追加した先頭曲から再生します。"},
	"play playlist": {"play playlist INSTANCE ID", "Append a playlist and play its first added entry.", "プレイリストを追加し、追加した先頭曲から再生します。"},
	"pause":         {"pause", "Pause playback.", "再生を一時停止します。"},
	"resume":        {"resume", "Resume paused playback; a stopped session is not resumed.", "一時停止から再開します。停止済みセッションは再開しません。"},
	"toggle":        {"toggle", "Toggle play/pause atomically.", "再生・一時停止を切り替えます。"},
	"stop":          {"stop", "Stop playback, preserving the queue.", "キューを残して再生を停止します。"},
	"seek":          {"seek SECONDS", "Seek to a finite, nonnegative position in seconds.", "0以上の秒数で再生位置を指定します。"},
	"volume":        {"volume PERCENT", "Set volume from 0 to 100 percent.", "音量を0〜100%で指定します。"},
	"next":          {"next", "Select the next queued item using the configured playback modes.", "再生モードに従って次のキュー項目へ進みます。"},
	"previous":      {"previous", "Select the previous queued item.", "前のキュー項目へ移動します。"},
	"sources":       {"sources", "List configured Source instances, including unavailable accounts.", "設定済みSourceを表示します。利用できないアカウントも確認できます。"},
	"instances":     {"instances", "List all configured connector instances and their health.", "コネクタのインスタンスと稼働状態を表示します。"},
	"use":           {"use INSTANCE", "Choose the runtime default Source; current playback and queue are preserved.", "既定のSourceを切り替えます。現在の再生とキューは維持します。"},
	"reload":        {"reload", "Reload trusted connector configuration without restarting the daemon.", "Daemonを再起動せず、コネクタ設定を再読み込みします。"},
	"search":        {"search [INSTANCE] QUERY [--offset N] [--limit N]", "Search the specified or default Source. Offset defaults to 0; limit defaults to 20 (1–50). Quote multiword queries.", "指定または既定のSourceを検索します。offsetは0、limitは20（1〜50）が既定です。空白を含む検索語は引用符で囲みます。"},
	"browse": {"browse [INSTANCE] [--offset N] [--limit N] [--collection artists|albums|playlists | --parent-kind artist|album|playlist --parent ID]", "Browse tracks or a collection. Parent queries require INSTANCE. Offset: 0; limit: 20 (1–50).",
		"曲やコレクションを一覧表示します。親を指定する場合はINSTANCEも必要です。offset: 0、limit: 20（1〜50）。"},
	"albums":            {"albums [INSTANCE] [--offset N] [--limit N]", "List albums from the specified or default Source. Offset: 0; limit: 20 (1–50).", "指定または既定のSourceのアルバム一覧。offset: 0、limit: 20（1〜50）。"},
	"artists":           {"artists [INSTANCE] [--offset N] [--limit N]", "List artists from the specified or default Source. Offset: 0; limit: 20 (1–50).", "指定または既定のSourceのアーティスト一覧。offset: 0、limit: 20（1〜50）。"},
	"playlists":         {"playlists [INSTANCE] [--offset N] [--limit N]", "List playlists from the specified or default Source. Offset: 0; limit: 20 (1–50).", "指定または既定のSourceのプレイリスト一覧。offset: 0、limit: 20（1〜50）。"},
	"import-url":        {"import-url INSTANCE URL", "Import a public URL into the queue without starting playback.", "公開URLをキューに追加します。再生は開始しません。"},
	"play-url":          {"play-url INSTANCE URL", "Import a public URL through the chosen Source and play the added entry.", "指定したSourceで公開URLを解決・追加し、再生します。"},
	"queue":             {"queue [list|play|add|add-many|remove|move|clear|modes|album|playlist]", "With no subcommand, list the queue. Entries keep stable IDs, including duplicates.", "サブコマンド省略時はキュー一覧を表示します。同じ音源を複数登録でき、各項目に固有IDがあります。"},
	"queue play":        {"queue play [ENTRY_ID]", "Without an ID, restart playback from the first queue entry. EOF advances through the queue using existing repeat/shuffle modes. With an ID, start that entry.", "ID省略時はキュー先頭から再生し直します。曲の自然終了で次へ進み、既存のリピート・シャッフル設定を維持します。ID指定時はその項目から再生します。"},
	"queue list":        {"queue list [--offset N] [--limit N]", "List queue entries. Offset defaults to 0; limit defaults to 20 (1–100). Also available as dfmpc queue.", "キュー一覧。offsetは0、limitは20（1〜100）が既定です。dfmpc queue でも表示できます。"},
	"queue add":         {"queue add FILE | queue add INSTANCE ITEM_ID", "Append a local file or Source track. Relative file paths are made absolute. Playback is not started.", "ローカルファイルまたはSourceの曲を追加します。相対パスは絶対パスに変換し、再生は開始しません。"},
	"queue add-many":    {"queue add-many INSTANCE ITEM_ID...", "Append tracks from one Source, allowing duplicate items.", "一つのSourceから複数曲を追加します。重複登録も可能です。"},
	"queue remove":      {"queue remove ENTRY_ID", "Remove the exact queue entry; never guesses an ID.", "指定したキュー項目を削除します。削除対象のIDは省略できません。"},
	"queue move":        {"queue move ENTRY_ID [BEFORE_ID]", "Move before another entry; omit BEFORE_ID to move to the end.", "別の項目の前へ移動します。BEFORE_ID省略時は末尾へ移動します。"},
	"queue clear":       {"queue clear", "Clear queued entries; current playback is preserved.", "キュー項目を消去します。現在の再生は維持します。"},
	"queue modes":       {"queue modes", "Show repeat/shuffle settings without changing them.", "リピート・シャッフル設定を変更せず確認します。"},
	"queue album":       {"queue album INSTANCE ID", "Append album tracks without starting playback.", "アルバムの曲を追加します。再生は開始しません。"},
	"queue playlist":    {"queue playlist INSTANCE ID", "Append playlist tracks without starting playback.", "プレイリストの曲を追加します。再生は開始しません。"},
	"repeat":            {"repeat off|track|queue", "Set repeat mode explicitly.", "リピートを無効・1曲・キュー全体から指定します。"},
	"shuffle":           {"shuffle on|off", "Enable or disable queue shuffle.", "キューのシャッフルを有効・無効にします。"},
	"metadata":          {"metadata [INSTANCE ITEM_ID] [--refresh]", "Show current or specified track metadata; --refresh explicitly refreshes provider observations.", "現在曲または指定曲のメタデータを表示します。--refresh は取得情報を再確認します。"},
	"artwork":           {"artwork [INSTANCE ITEM_ID] | artwork save DESTINATION", "List artwork for the current or specified track. save downloads current artwork to a new file.", "現在曲または指定曲のアートワーク一覧。save は現在曲の画像を新規ファイルへ保存します。"},
	"artwork save":      {"artwork save DESTINATION", "Save current artwork as a new 0600 file. Existing files are never overwritten.", "現在曲の画像を0600の新規ファイルに保存します。既存ファイルは上書きしません。"},
	"lyrics":            {"lyrics [INSTANCE ITEM_ID]", "Show current or specified track lyrics by language/layer. --json retains full timing/cue data.", "現在曲または指定曲の歌詞を言語・レイヤー別に表示します。--json では時刻・cue情報をすべて保持します。"},
	"chapters":          {"chapters [INSTANCE ITEM_ID] [--refresh]", "List chapters for the current or specified track, with one-based chapter numbers.", "現在曲または指定曲のチャプターを1始まりの番号で表示します。"},
	"chapter":           {"chapter NUMBER", "Seek to a chapter of the current track (number starts at 1).", "現在曲のチャプターへ移動します。番号は1から始まります。"},
	"players":           {"players", "List managed Player client processes.", "管理対象のPlayerクライアントプロセスを表示します。"},
	"player":            {"player restart INSTANCE", "Manage an explicitly configured Player client.", "設定済みのPlayerクライアントを操作します。"},
	"player restart":    {"player restart INSTANCE", "Restart a Player client without restarting playback or the daemon.", "再生やDaemonを再起動せず、Playerクライアントだけを再起動します。"},
	"credential":        {"credential status|set|delete INSTANCE REF", "Manage credential references; there is no public read operation.", "資格情報の参照を管理します。秘密の読み出しAPIはありません。"},
	"credential status": {"credential status INSTANCE REF", "Check whether a credential is configured/locked; never show its value.", "資格情報の登録・ロック状態を確認します。秘密の値は表示しません。"},
	"credential set":    {"credential set INSTANCE REF --stdin", "Store a secret from stdin. Never supply passwords as arguments; reload to apply rotated credentials.", "標準入力から秘密を保存します。パスワードは引数に渡さず、更新後はreloadで反映します。"},
	"credential delete": {"credential delete INSTANCE REF", "Delete the exact credential reference; never guesses a reference.", "指定した資格情報を削除します。参照の省略や推測は行いません。"},
	"setup":             {"setup [status|list|describe|add]", "Without a subcommand, start the interactive account wizard. Forms come from the trusted plugin.", "省略時は対話式アカウント登録です。入力フォームは登録済みプラグインが宣言します。"},
	"setup status":      {"setup status", "Show persisted account IDs and active configuration paths.", "保存済みアカウントIDと現在の設定ファイルの場所を表示します。"},
	"setup list":        {"setup list", "Alias for setup status.", "setup status と同じ設定一覧を表示します。"},
	"setup describe":    {"setup describe IMPLEMENTATION", "Show a plugin's declared setup forms without authenticating.", "認証せず、プラグインが宣言する入力方式を確認します。"},
	"setup add":         {"setup add IMPLEMENTATION --id NAME [--form FORM] [--set FIELD=VALUE]... [--secret-stdin FIELD] [--default] [--metadata-provider INSTANCE]...", "Register a new account: test the connection, store secrets in the keyring, save configuration and reload. Public fields use --set; secrets use hidden prompts or --secret-stdin. --json disables implicit prompts. Existing IDs are not overwritten.", "アカウントを新規登録し、接続確認・キーリング保存・設定保存・反映を行います。公開項目は--set、秘密は非表示入力か--secret-stdinを使います。--jsonでは自動プロンプトなし。既存IDは上書きしません。"},
}

func helpText(c i18n.Catalog, en, ja string) string {
	if c.Language == "ja" {
		return ja
	}
	return en
}

// handleCommandHelp runs before socket lookup, stdin reads or any IPC. Only
// exact help flags are recognized; --set username=--help stays a literal value.
func handleCommandHelp(args []string, out io.Writer, c i18n.Catalog) (bool, error) {
	if len(args) == 0 {
		return true, writeCommandHelp(out, "", c)
	}
	if args[0] == "help" {
		topic := strings.Join(args[1:], " ")
		if topic != "" {
			if _, ok := commandHelp[topic]; !ok {
				return true, i18n.MessageError("error.help_topic")
			}
		}
		return true, writeCommandHelp(out, topic, c)
	}
	if len(args) == 1 && (args[0] == "credential" || args[0] == "player") {
		return true, writeCommandHelp(out, args[0], c)
	}
	for i, arg := range args {
		if arg == "--" {
			break
		}
		if arg != "--help" && arg != "-h" && arg != "-help" {
			continue
		}
		topic := ""
		for n := 1; n <= i; n++ {
			candidate := strings.Join(args[:n], " ")
			if _, ok := commandHelp[candidate]; ok {
				topic = candidate
			}
		}
		if topic == "" {
			return true, i18n.MessageError("error.help_topic")
		}
		return true, writeCommandHelp(out, topic, c)
	}
	return false, nil
}
func writeCommandHelp(out io.Writer, topic string, c i18n.Catalog) error {
	var text strings.Builder
	if topic == "" {
		fmt.Fprintln(&text, c.Text("help.intro"))
		fmt.Fprintln(&text, "usage: dfmpc [global options] COMMAND [ARGS]\n       dfmpc help [COMMAND [SUBCOMMAND]]")
	} else {
		entry := commandHelp[topic]
		fmt.Fprintln(&text, "usage: dfmpc [global options] "+entry.usage)
		fmt.Fprintln(&text, "\n"+helpText(c, entry.en, entry.ja))
	}
	children := []string{}
	for path := range commandHelp {
		parent, _, _ := strings.Cut(path, " ")
		if topic == "" && !strings.Contains(path, " ") || topic != "" && parent == topic && strings.Count(path, " ") == 1 {
			children = append(children, path)
		}
	}
	sort.Strings(children)
	if len(children) > 0 {
		fmt.Fprintln(&text, "\n"+helpText(c, "Commands:", "コマンド:"))
		for _, child := range children {
			entry := commandHelp[child]
			fmt.Fprintf(&text, "  %-24s %s\n", strings.TrimPrefix(child, topic+" "), helpText(c, entry.en, entry.ja))
		}
	}
	fmt.Fprintln(&text, "\n"+helpText(c, "Global options (before the command):", "グローバルオプション（コマンドの前に指定）:"))
	fmt.Fprintln(&text, "  --socket PATH   "+helpText(c, "Daemon Unix socket (default: XDG_RUNTIME_DIR/dfmpd/control.sock)", "Daemonソケット（既定: XDG_RUNTIME_DIR/dfmpd/control.sock）"))
	fmt.Fprintln(&text, "  --json          "+helpText(c, "Machine-readable output; help is always text", "機械向けJSON出力（ヘルプは常にテキスト）"))
	fmt.Fprintln(&text, "  --lang ja|en    "+helpText(c, "Display language (default: locale)", "表示言語（既定: ロケール）"))
	fmt.Fprintln(&text, "  --help, -h      "+helpText(c, "Show help, including after a subcommand", "ヘルプを表示（サブコマンドの後でも指定可）"))
	fmt.Fprintln(&text, "\n"+helpText(c, "Examples:", "使用例:"))
	switch topic {
	case "queue", "queue play":
		fmt.Fprintln(&text, "  dfmpc queue\n  dfmpc queue play\n  dfmpc queue play 8")
	case "setup", "setup add":
		fmt.Fprintln(&text, "  dfmpc setup\n  dfmpc setup add library --id home --set server=https://music.example.invalid --set username=alice --default")
	case "search":
		fmt.Fprintln(&text, `  dfmpc search "track title"`)
		fmt.Fprintln(&text, `  dfmpc --json search home "track title" --limit 10`)
	default:
		if topic == "" {
			fmt.Fprintln(&text, "  dfmpc queue play\n  dfmpc queue play --help\n  dfmpc help setup add")
		} else {
			fmt.Fprintln(&text, "  dfmpc help "+topic)
		}
	}
	n, e := io.WriteString(out, text.String())
	if e == nil && n != text.Len() {
		return io.ErrShortWrite
	}
	return e
}
