# Queueとコレクション（実験仕様）

QueueはCore所有。Entryは固有entry_idとMedia Identityだけを持ち、同じIdentityを
何度でも登録できる。配送URL、認証値、Descriptorは保持/公開しない。上限1024件。

| メソッド | params |
|---|---|
| queue.add | identity, expected_revision? |
| queue.add_many | identities, before_id?, expected_revision? |
| queue.list | offset?, limit?, expected_revision? |
| queue.remove / queue.play | entry_id, expected_revision? |
| queue.move | entry_id, before_id?, expected_revision? |
| queue.clear | expected_revision? |
| queue.configure | repeat?, shuffle?, expected_revision? |
| queue.next / queue.previous | expected_revision? |
| queue.add_collection | subject, expected_revision? |

省略したbefore_idは末尾。moveのbefore_idは移動前のEntry IDで、表示順だけを変える。
expected_revision不一致はrevision_conflictとして変更前に拒否する。省略は無条件操作。
listは既定20/最大100件で、64 KiBフレームに収まるよう短縮する。next_offsetを使う。
ページを跨ぐときは最初のrevisionをexpected_revisionに指定して混在を検出できる。

add_manyは1〜1024件。入力JSON自体にもIPCフレーム上限が適用される。
全Identity/Source/挿入先/容量を検証してから一度だけ変更し、部分追加しない。
結果はadded_entry_idsを返し、全Identityを重複して返さない。失敗したバッチでIDを消費しない。
revisionは再生選択/不確実性を含むQueue状態の変更でも進む。

現在曲とQueue内の位置は分離する。現在曲を削除/clearしても再生は続く。
Snapshot.current.entry_idが空なら、Queueから切り離された現在曲。Stop後もStartで再Resolveできる。
Sourceの置換/削除は、Queueだけでなくこの現在曲が参照している場合も拒否する。
操作結果が不明な試行中Entryは削除/clearできず、明示的なplay/stopで不確実性を解消する。
clearをStopの代わりにしない。配送資源は実際の置換/Stop/終了に合わせて解放する。

## ナビゲーションとモード

- Playing: 隣接項目をResolveして再生する。
- Paused: play_paused能力があるPlaybackでは、隣曲を一時停止のまま読み込む。
  非対応Playbackでは状態を変更せずunsupported_state。Play→Pauseの疑似対応はしない。
- Stopped/終端Idle: 選択だけ変更し、Resolve/再生は行わない。Startで再生する。
- Loading/障害/結果不明: 明示的なエラー。境界ではqueue_boundary。

repeatはoff（既定）/track/queue。trackは自然EOFだけ同じ曲を再Resolveし、Nextは隣へ進む。
queueは端で循環する。Stopや失敗をEOFと扱わず、失敗曲を無限再試行しない。
自然終了の処理は同じ再生generationで一度だけ起動し、Stop等の新しい意図があれば破棄する。

shuffleは既定false。Entry IDの巡回順を別に作り、表示順を破壊しない。
有効化時は現在曲を先頭に保ち、既存の実際の履歴も維持する。追加曲は現在位置より後へ
挿入し、既存の巡回順の相対関係を維持する。削除Entryは巡回順/履歴から除く。
Previousは実際の再生/選択履歴を優先し、履歴がない場合は巡回順の前項目を使う。
履歴は最大1024件。モード切替や並べ替えで現在曲を再生し直さない。

QueueResultにrepeat/shuffle/revision、Snapshotにrepeat/shuffle/queue_revisionを含める。
永続化は設定で有効にできる。以下を参照。

## 永続化

```toml
# dfmpd.toml
[queue]
persist = true
# 省略時はXDG_STATE_HOME/dfmpd/queue.json、未設定なら~/.local/state配下
# state_file = "/absolute/private/state/queue.json"
```

既存設定では既定無効。セットアップ補助で生成する新規設定は有効で、
`--no-queue-persistence`で無効化できる。指定パスはdaemon設定ファイルからの相対でもよい。
保存先ディレクトリ0700、ファイル0600、同じ状態ファイルを使うwriterは一つだけ。
symlinkや他者所有ファイルは拒否し、破損ファイルを捨てて空Queueにすることはしない。
設定の切替はDaemon再起動が必要。状態ファイルを外部編集する場合は先にDaemonを止める。

Queue/現在曲Identity/選択/Entry ID採番/Repeat/Shuffle巡回順/履歴を保存する。
Descriptor、配信URL、認証情報、再生位置、再生中フラグは保存しない。
SourceインスタンスIDは再起動後も同じ接続先/アカウントを指すよう維持する。
別アカウントへ切り替えるために既存IDを再利用しない。
起動時は必ず停止状態で、Start時に改めてResolveする。Sourceが未設定の参照も勝手に消さない。

ファイルI/OはCoreの再生workerから分離し、最新Snapshotを上限付きで非同期保存する。
同じディレクトリの一時ファイルへ書き、fsync/rename/directory fsyncで置換する。
Snapshot.persistence.saved_revision/pending/errorで保存状況を公開する。
操作受付は永続保存の完了ではなく、pending中のクラッシュでは未保存の最新変更が失われ得る。
通常終了では有限時間の最終flushを行う。書込失敗はwrite_failedとして公開し、
再生を止めず、次の変更/終了時に最新状態の保存を試みる。変更操作のネットワーク再送はしない。
OSの停止しないI/Oや電源断に対して無条件の保存成功を保証しない。

## 汎用コレクション展開

queue.add_collectionのsubjectはalbumまたはplaylist参照。
Sourceの任意能力source.childrenで全ページを取得し、track参照だけを検証してから
通常のadd_manyへ渡す。Navidrome専用のキュー処理はCoreに置かない。
順序と重複を維持する。空/容量超過/途中失敗で部分投入しない。全処理は最大30秒。
一つのコネクタセッションを借用し続け、CoreのSource registry revisionも確認するため、
途中のreloadで旧アカウントのIDが別アカウントへ登録されることはない。
リモートサービスの一覧に版付きスナップショットがない場合、その同時変更までは保証しない。
再生は別操作。CLIのplay album/playlistは展開後の最初の新Entryを一度だけ再生する。
再生失敗時も投入済みQueueは保持し、ロールバックや自動再送をしない。

```sh
dfmpc albums home --limit 20
dfmpc artists home --limit 20
dfmpc playlists home --limit 20
dfmpc browse home --parent-kind artist --parent ARTIST_ID
dfmpc browse home --parent-kind album --parent ALBUM_ID
dfmpc play album home ALBUM_ID
dfmpc queue playlist home PLAYLIST_ID
dfmpc play playlist home PLAYLIST_ID
dfmpc queue add-many home TRACK_ID_1 TRACK_ID_2
dfmpc queue move ENTRY_ID BEFORE_ENTRY_ID
dfmpc repeat queue
dfmpc shuffle on
dfmpc queue modes
dfmpc queue clear             # 現在曲の再生は続く
dfmpc stop
```
