# Player・情報取得API（実験仕様）

ローカルUnixソケット上の改行区切りJSON-RPC 2.0。フレーム上限64 KiB、同時接続16。
バッチは全体を拒否する。既存のPlayback/Queueメソッドを維持する。停止・再開の契約は下記の状態遷移で統一する。
client transportはSDKの `control` パッケージ。プラグイン通信とは別契約。
通常のクライアント要求は15秒、Coreの各操作は3秒、Resolve・情報取得は最大10秒を基本にする。

## 操作と状態

| メソッド | params | 結果 |
|---|---|---|
| `player.state` | `{}` | 下記スナップショット |
| `player.instances` | `{}` | Core管理のPlayerプロセスのinstance_id/state。実行パスや診断は非公開 |
| `player.start` | `{}` | 現在の開始／再開の受付 |
| `player.toggle` | `{}` | Core内で判断する原子的なPlayPause |
| `player.seek_relative` | `{seconds,generation?,boot_id?}` | 相対シークの受付 |
| `player.set_position` | `{seconds,generation?,boot_id?}` | 対象世代を検証した絶対シークの受付 |
| `playback.volume` | `{percent}` | 0〜100の音量操作の受付 |
| `player.subscribe` | `{}` | 専用接続への購読受付 |

スナップショットは `boot_id / revision / generation / state / observed_at / rate / outcome / controls`、
追加の `session_active / transition / stop_reason / seek_revision`、
任意の `current / position_seconds / duration_seconds / volume_percent` を持つ。
`current` は `entry_id / identity / metadata`。音声Descriptorや認証情報は含まない。
`controls` はcan_play/can_pause/can_seek/can_next/can_previous/can_volume。
状態はidle/loading/playing/paused/failed。不明な位置・長さは省略し、0で代用しない。

状態はDaemon側で操作後と毎秒観測して共有する。継続位置の補間はPlayer側で行う。
同じメディアの再読み込みも別generationになる。Daemon再起動ではboot_idが変わる。
`outcome=unknown`では現在項目を確定せず、明示的な再生／停止で不確実性を解消する。
成功応答は操作の受付であり、実音出力を証明しない。変更操作の自動再送はしない。

`player.subscribe` の応答は `{subscribed:true}`。続いて同じ接続へ
`{jsonrpc:"2.0",method:"player.changed",params:Snapshot}` を送る。
登録時の初期状態と後続更新は同じ順序付き経路に載る。
通知には要求IDを付けない。この接続で他の要求を多重化せず、通常要求には別接続を使う。
購読キューは16件。遅い購読者は切断し、再接続時に新しいスナップショットから同期する。
SDK Watchは初期応答・初期状態の待機を5秒に制限し、その後は呼び出し元のcontextで寿命を管理する。

## Source・情報

| メソッド | params | 結果 |
|---|---|---|
| `source.list` / `connector.list` | `{}` | 有効な外部インスタンス、能力、稼働状態。設定・秘密値は非公開 |
| `source.search` / `source.browse` | `{instance_id,query?,offset?,limit?}` | items/offset/next_offset。既定20、上限50 |
| `media.metadata` | `{subject?}` | provider_instance/observed_at/document |
| `media.artwork` | `{subject?}` | subject/items（不透明な画像IDとrole） |
| `artwork.read` | `{instance_id,id,offset?,limit?}` | id/offset/total/mime/data（base64） |
| `media.lyrics` | `{subject?,document_id?,offset?,limit?}` | subject/document_id/offset/total/data（base64） |

`subject` は `{instance_id,kind,id}`。省略時は要求受付時の現在項目を使う。
現在項目が変わっても返却subjectは取得対象を指す。UIはgeneration等と照合して採用する。
Sourceの検索結果はreferenceとMetadataだけを持つ。`source.resolve` は公開せず、再生直前に内部から呼ぶ。
キュー追加は従来の `queue.add {identity:{source_id,item_id}}` を使う。

Artworkのチャンクは最大32768バイト、画像全体16 MiB。画像IDはセッション内の不変な表現を指す。
Lyricsも最大32768バイトの分割取得。最初の応答のsubject/document_idを後続要求へ指定し、全体2 MiB以内。
文書はsubject/enhanced/layers。原文main、読みpronunciation、翻訳translationを独立に保持する。
offset_msが正の場合は早く表示する。時刻はミリ秒、cueのbyte_start/byte_endはCueLine.valueの
UTF-8に対する両端を含むバイト位置。加工・正規化後の文字列へ適用しない。

情報なし、未対応、認証失敗、通信障害、期限切れをerror.data.kindで区別する。
失敗した取得は再生を止めず、公開応答にプロバイダーの生HTTP診断を出さない。
設定値の参照・更新、イベント履歴の再送、Playerの権限分離・リモートHTTP公開は未実装。
このAPIへ接続できる同一ユーザーのローカルクライアントを信頼するモデルである。

### Runtime Source selection

`source.select {"instance_id":"personal"}` changes only the daemon-wide default
for discovery. `source.search`/`source.browse` accept an omitted or empty
instance_id and use that default. Queue and current-item references remain bound
to their original instance. `daemon.reload {}` rereads trusted startup files;
see configuration.md for atomicity, queue protection and timeout semantics.

## 再生セッションと停止契約

キューの選択項目とセッション寿命は別。`session_active`は明示的な再生要求から
停止観測・最終EOF・障害までを表し、曲間のResolve中や一時停止中も有効。
`transition`はresolving/advancing/loading/stopping、`stop_reason`は
stopped/ended/failed/unknown（該当なしは省略）。既存stateのidleを停止理由として使わない。
選択曲は停止後も保持し、Descriptor・直接再生入力は公開しない。

- Play/Start：Playingなら何もしない、Pausedなら同じ位置から再開、停止後は選択曲を再Resolveして先頭から再生。直接ファイル再生も同じ契約。
- Pause：Idleでは何もしない。Resolve中は一時停止意図を保持する。
- Resume：Pausedだけ再開し、Stop/EOF後は再生しない。不確実な状態・障害では拒否する。
- Toggle：PlayingをPause、それ以外はStart。対象なしは何もしない。
- Stop：進行中Resolveの意図を無効化する。成功受付と停止の観測を区別し、確認前はstopping。繰り返し可能。
- 変更操作のタイムアウトはoutcome=unknownを維持し、自動再送しない。

Next/PreviousはPlayingでは再生、Pausedでは能力を検証してPause状態のまま読込、
Stoppedでは選択だけ変更する。Queue編集・モードの現行仕様は[queue.md](queue.md)を参照。
自然EOFから次曲のResolve中はsession_activeを維持し、最後の曲でのみ終了する。
Resolve失敗時は元の再生を維持する。世代・意図トークンの一致しない遅延完了は破棄する。
シーク成功を`seek_revision`で識別する。PlayerのSetPositionはboot_idとgenerationを
両方指定し、Daemon再起動や曲変更をまたぐ古い要求を拒否する。

## Linuxでの運用

`contrib/systemd/dfmpd.service`はフォアグラウンドDaemonをsystemd user serviceで管理する。
CLIは起動管理を行わず、`dfmpc doctor`で接続・Playback・コネクタの状態と対処方法を確認する。
CLIの通常出力は人向け表示とし、検索/キュー等は表、詳細/操作結果は項目別表示、watchは時刻付き状態要約とする。`--json` の明示指定時のみ従来の機械向けJSONを返す（watchは1行1snapshot）。パイプでも自動でJSONへ切り替えない。
詳細な導入手順はdevelopment-setup.mdを参照。
