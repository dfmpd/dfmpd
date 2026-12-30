# Quickshellクライアントへの引き渡し仕様

更新: 2026-12-30。対象: 現行の実験的public IPC API version 1。
UIを作るCodexは最初に本書、player-api.md、configuration.mdを読み、
追加機能の有無を実Daemonで検証すること。daily-use.mdの未実装目標は利用可能APIではない。

## 境界

Quickshellは独立Playerクライアント。再生・Queue・情報採用はDaemonが所有する。
Navidromeへの直接接続、mpv IPCの直接操作、資格情報の取得、Daemon自動起動をしない。
MPRISはOSのメディア連携に使い、詳細歌詞/Queue/設定の共通APIの代用にしない。
UI固有の表示/テーマ/表示言語はUI側で管理する。

## 接続とフレーム

- Unix socket: `$XDG_RUNTIME_DIR/dfmpd/control.sock`。XDG_RUNTIME_DIRは絶対パス。
- UTF-8 JSON-RPC 2.0、一メッセージ一行、改行込み64 KiBまで。
  ソケット読み取りの一チャンクが一メッセージとは限らない。分割受信/複数行受信を処理する。
  未完行が上限を超えたら切断する。JSON文字列中の改行はエスケープする。
- 通常接続では一度に一要求を送る。購読は別の専用接続。
- IDは接続内で再使用しない文字列を推奨。応答IDを必ず検証する。
- 通常要求のクライアント期限は15秒、reload/queue.add_collectionは最大30秒のサーバー処理を考慮して35秒。
  無期限待機をしない。バッチ要求は全体が拒否される。
- 不明な追加フィールドを許容し、必要フィールド/型/版は検証する。
  大きな整数revisionをJavaScriptのNumberへ無条件変換しない。
  実装言語の安全整数を超えたら再接続で解決した扱いにせず、対応不能を明示する。

初回に`daemon.info`を呼び、api_versionと能力を確認する。
現行の能力はqueue/player/subscriptions/informationのboolean。将来の細粒度能力は別途追加する。
未知のメソッドに対して-32601が返る場合は、その機能を未対応として扱う。

```json
{"jsonrpc":"2.0","id":"q1","method":"daemon.info","params":{}}
{"jsonrpc":"2.0","id":"q2","method":"player.state","params":{}}
{"jsonrpc":"2.0","id":"q3","method":"queue.list","params":{"offset":0,"limit":20}}
```

これらはそれぞれ独立した一行として送る。配列へまとめない。

## 状態と購読

専用接続で次を送り、受付応答の後のplayer.changed通知を読む。

```json
{"jsonrpc":"2.0","id":"watch1","method":"player.subscribe","params":{}}
```

受付結果は`{"subscribed":true}`。通知はIDを持たず、paramsがSnapshot。
初期Snapshotと後続通知は同じ順序付き経路から届く。別のplayer.stateと結合して
購読開始までの欠落を補おうとしない。

| フィールド | UIでの意味 |
|---|---|
| boot_id | Daemon起動ごとの識別子。変更時は古い選択/シーク対象を無効化 |
| revision | 同一起動内のSnapshot更新順序 |
| generation | 同じ曲の再読み込みも区別する再生世代 |
| state | idle/loading/playing/paused/failed |
| session_active | OS連携を公開する再生セッションの寿命。Pauseや曲間もtrueの場合がある |
| transition | resolving/advancing/loading/stopping。表示用の処理中状態 |
| stop_reason | stopped/ended/failed/unknown。省略される場合がある |
| current | 任意。entry_id/identity/metadata。選択は実音出力の証明ではない |
| outcome | none/accepted/unknown。unknownを停止成功と表示しない |
| position_seconds/duration_seconds/volume_percent | 任意。欠落を0で代用しない |
| observed_at/rate | 位置の観測時刻と進行速度 |
| seek_revision | シーク成功による不連続な位置変化の識別 |
| controls | can_play/can_pause/can_seek/can_next/can_previous/can_volume |

位置は受信時刻をUIの単調時計で記録して補間する。異なるプロセスの単調時計値を
直接比較しない。playing以外では進めず、長さが分かれば範囲を制限する。
シーク/世代変更では補間をリセットする。観測時刻の時計ずれは再同期で扱う。

購読バッファは16件。遅いクライアントは切断される。切断時は操作可能状態を無効にし、
上限付きバックオフで再接続して初期Snapshotを取得する。通知履歴の再送はない。
購読が無音になった場合も期限を設け、接続が生きていると断定しない。
切断は再生停止を意味せず、UI再接続時に再生要求を送り直さない。

## 操作

| 用途 | メソッド/params |
|---|---|
| 再生開始/再開 | player.start {} |
| Play/Pause | player.toggle {} |
| Pause/Resume/Stop | playback.pause / playback.resume / playback.stop {} |
| 相対シーク | player.seek_relative {seconds,boot_id,generation} |
| 絶対シーク | player.set_position {seconds,boot_id,generation} |
| 音量 | playback.volume {percent}、0〜100 |
| Next/Previous | queue.next / queue.previous {} |
| Queue項目再生 | queue.play {entry_id} |

Play/Pauseの判断をUIでstatus取得→pause/resumeの二操作に分割せず、toggleを使う。
Stop後のResumeは再生しない。Startは選択曲を再Resolveし先頭から開始する。
Next/PreviousはPlaying/Paused/Stoppedで状態を保って移動する。PausedはPlaybackの
play_paused能力が必要。詳細はqueue.md。controlsがfalseの操作を有効表示しない。
利用可能操作はcontrolsを使用するが、要求時にも状態が変わり得るためエラーを処理する。

```json
{"jsonrpc":"2.0","id":"seek1","method":"player.set_position","params":{"seconds":42,"boot_id":"STATEから取得","generation":123}}
```

シーク時には表示していたSnapshotのboot_idとgenerationをそのまま指定する。
stale_state時に新世代へ同じシークを自動送信しない。

成功応答は操作の受付であり、UIは後続Snapshotで観測結果を反映する。
応答待ち中の切断/期限切れは「実行された可能性あり」。変更操作を再送せず、
状態を再取得して利用者へ不確実性を示す。読み取り再試行と変更再送を区別する。

## SourceとQueue

source.list/connector.listでインスタンスと能力を取得する。設定/認証情報は返らない。
検索は`source.search {instance_id,query,offset,limit}`、現行browseは同じ平坦な検索経路。
instance_id省略時はDaemonの共通デフォルトを使う。UIごとのブラウズ対象は明示指定が安全。
source.selectは全クライアント共通のデフォルトを変更する。
limitは1〜50、next_offsetがあればその値を使う。件数から次ページを推測しない。

検索結果のreferenceは`{instance_id,kind,id}`。trackをQueueへ追加する場合は
`queue.add {identity:{source_id:reference.instance_id,item_id:reference.id}}`へ対応付ける。
album/artistをtrackとして追加しない。階層取得には任意能力source.childrenを確認し、
`source.children {instance_id,collection:"artists"|"albums"|"playlists",offset,limit}`、
またはcollectionの代わりに`parent:{instance_id,kind,id}`を指定する。
artistの子はalbum、album/playlistの子はtrack。旧source.browseの意味は変更していない。
`queue.add_collection {subject,expected_revision?}`でalbum/playlistを原子的に追加できる。
詳細な編集/モード/競合契約はqueue.mdを参照する。

queue.listはoffset/limit方式、既定20、最大100。レスポンスサイズに合わせて
件数が短縮されるためnext_offsetを使う。revisionが途中で変わったら一覧を再取得する。
同じIdentityの重複を許可し、UI選択/削除/再生は固有entry_idで行う。
現在曲の削除/clearは再生を継続し、current.entry_idが空になる。
結果不明の試行中項目は削除を拒否する。Stopとclearを同じ操作として扱わない。

## Artwork/Lyrics

media.metadata/media.artwork/media.lyricsはsubject省略で要求受付時の現在曲を対象とする。
UIが表示する対象を固定したい場合は`{instance_id,kind:"track",id}`を明示する。
結果のsubjectとUI表示中の対象を比較し、別曲の遅延結果を適用しない。
複数非同期要求を出す場合はUI側の要求世代も使う。

Artwork一覧には画像ID/roleがあり、artwork.readはinstance_id/id/offset/limitで取得する。
チャンク上限32768 byte、画像全体16 MiB。base64を復号し、ID/offset/total/MIMEと
総量を検証する。任意のprovider URLを画像表示エンジンへ渡さない。

Lyricsはmedia.lyricsでsubject/document_id/offset/limitを指定する。最初の応答にある
document_idを後続要求でも使い、異なる文書のチャンクを結合しない。
チャンク上限32768 byte、文書全体2 MiB。全体取得後にUTF-8 JSONとして解析する。
原文main/読みpronunciation/翻訳translationは並列レイヤー。行数やタイミングの
一対一対応を仮定しない。歌唱担当agentsとcueの対応を保持する。
cueのbyte_start/byte_endはUTF-8の両端を含むバイト位置でありQML文字列添字ではない。
文字列を正規化してから元のoffsetを当てない。offset_ms正値は早く表示する。
未知の将来レイヤーはクラッシュせず未対応扱いとし、原文を破壊しない。
Chaptersは末尾の追加契約を参照。

## 設定、Player管理、エラー、翻訳

- daemon.reloadは信頼された設定の再読み込み。設定保存APIではない。
  現状、Playback/Player登録変更はDaemon再起動が必要。
- player.instancesはCore管理のPlayerプロセスのinstance_idとstateを返す。
  runningはOSプロセス作成の確認であり、MPRIS/外部連携の成功保証ではない。
- 秘密値の読み出しAPIと汎用GUI設定保存APIはない。資格情報更新はcredentials API、新規アカウント登録はsetup APIを使う。設定ファイルの直接書き換えを
  UIの暫定管理APIとして実装しない。
- JSON-RPC error.codeとerror.data.kindを扱い、メッセージ文字列の比較で分岐しない。
  unsupported/not_found/unauthorized/unavailable/timed_out/canceledとQueue固有エラーを区別する。
  未知kindには安全な一般表示を用意する。
- UIの翻訳はja/enを初期対象とし、プロトコルキー・識別子・曲の原文を翻訳しない。
  現在のサーバーmessageは英語。翻訳キー/引数の追加は後続の版付き契約で扱う。
- token/URL/設定値をログへ出さない。Artwork/Lyricsの生データも通常診断には不要。

## UI実装側の受け入れテスト

1. 起動中/停止中/再起動後のDaemon、購読切断/再接続、遅い購読者を検証する。
2. 分割フレーム/複数フレーム/上限超過/不正JSON/不正IDをmockで検証する。
3. Stop→Resumeで再生しない、Startで先頭再生、古い世代へのseekが拒否されること。
4. 重複Queue項目、ページ途中のrevision変更、複数アカウントの同じitem IDを区別する。
5. 曲切替後に届くMetadata/画像/歌詞を適用しない。未知durationや欠損画像で動作する。
6. 秘密値を表示/ログへ出さない。未実装APIを機能として表示しない。
7. 日本語/英語、キーボード操作、フォーカス、文字拡大、色以外の状態表示を確認する。

試験は独立したprivate socket/設定を使用する。ユーザーの通常DaemonやQueueを
テスト用に勝手に停止/クリアしない。

## 追加された運用API

Snapshotにはqueue_revision/repeat/shuffleと任意のpersistenceがある。
再起動でQueueが復元されてもboot_idは変わり、古い操作対象は無効になる。
現在曲はQueue削除後も残り得る。current.entry_id欠落を「再生なし」にしない。
保存pending/errorを表示できるようにする。変更応答はディスク保存完了の保証ではない。

`source.import {instance_id?,uri}`は単曲参照、`queue.import_uri`はその原子的追加。
自動ルーティングが曖昧ならinstance_idを利用者に選ばせ、別アカウントで再試行しない。
`player.instances {}`で管理PlayerのOSプロセス状態を確認し、
`player.restart {instance_id}`は利用者の明示操作としてだけ送る。
起動状態runningはD-Bus初期化完了の保証ではない。

資格情報の保存・削除・状態は[credentials.md](credentials.md)のAPIを利用する。
秘密値の読出し、設定全文の返却、GUI用設定保存APIは存在しない。
値は入力欄から必要な要求だけへ渡し、ログ/履歴/永続UI状態へ保存しない。
表示言語はUIで選択し、kindコードを翻訳する。CLIの--langはIPC契約を変えない。

## Metadataとチャプター（追加契約）

初期Snapshotと後続通知に`information_revision`と`source_revision`がある。
情報の採用で再生generationは変えない。information_revision変更時に、同じcurrent.subjectの
情報を再取得できる。細部は[metadata.md](metadata.md)。既存media.artwork/media.lyricsのwireは維持する。

`media.metadata {subject?,refresh?}`は採用結果と`information_id`、`field_providers`、
プロバイダー別statusを返す。URLや認証情報は返らない。通常は5分・最大16件のキャッシュ。
`refresh:true`は明示的な読取再取得で、再生を読み直さない。
`media.chapters {subject?,refresh?}`はstateのvalue/empty/unsupported/unavailableを区別し、
subject/information_id/chapters/provider_instanceを返す。chaptersは
`[{title?,start_seconds,end_seconds?}]`。時間軸を別プロバイダーの断片と合成しない。
チャプター選択では表示していたSnapshotのboot_id/generationを付けて
player.set_positionを送り、古い曲なら拒否する。CLIのchapter Nだけが1始まりで、APIの秒位置はそのまま。

情報取得失敗で現在曲/Queue/Playbackを消さない。current.metadataの基本情報と
media.metadataは同じ採用経路に収束するが、非同期取得中はinformation_revisionがまだ進まない。
新しい曲やSource registryへの移行中に古い応答を適用しない。
全文読みレイヤーと翻訳はmainと独立の行数・言語・時間を持てる。
UTF-8 byte_start/byte_endは両端を含み、JSのUTF-16文字インデックスと直接混用しない。
