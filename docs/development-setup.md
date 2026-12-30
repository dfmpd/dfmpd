# Linux user serviceと開発環境

SDKは公開版 `v0.0.0-20261230133754-df96cfdf902a` に固定し、隣接SDKなしでビルドできる。
以下の一括生成/E2Eスクリプトは、各実装リポジトリを同じ親へ置く開発用の手順。
通常利用の導入と対話登録は、再編中のWebsiteの利用ガイドへ分離している。

共通ルートの0600 `.env`を使用するセットアップ補助とE2Eは
Core/contrib/developmentへ版管理する。スクリプトはこの兄弟ディレクトリ構成を前提とする。
.envはNAVIDROME_URL/NAVIDROME_USERNAME/NAVIDROME_PASSWORD、またはAPIキーを設定する。
認証ファイルや生成設定をGitへ追加しない。TLSはシステムCA検証を維持する。

```sh
# 共通ルートから。既存設定を上書きしない。
python3 Core/contrib/development/configure.py --build --managed-mpris \
  --config-dir "$HOME/.config/dfmpd" --bin-dir "$HOME/.local/bin"
```

複数アカウントは`--second-env /private/second.env`、または別インスタンスIDと0600の
設定ファイルで追加する。既存設定がある場合は生成し直さず、必要なバイナリを各Moduleから
`GOWORK=off go build -o "$HOME/.local/bin/実行ファイル名" ./cmd/実行ファイル名`で更新する。
Coreはdfmpd/dfmpc/dfmpd-configlang-toml、各プラグインは専用実行ファイルをビルドする。
設定に記録した実行ファイルパスも一致させる。

```sh
install -Dm644 Core/contrib/systemd/dfmpd.service "$HOME/.config/systemd/user/dfmpd.service"
systemctl --user daemon-reload
systemctl --user enable --now dfmpd.service
$HOME/.local/bin/dfmpc doctor
$HOME/.local/bin/dfmpc players
journalctl --user -u dfmpd.service -f
```

同じソケットを使用する手動Daemonは先に正常終了する。unitは既定のXDG設定を使用する。
`--managed-mpris`ではCoreがPlayerを所有する。以前のdfmpd-mpris.serviceが有効なら
`systemctl --user disable --now dfmpd-mpris.service`で停止してから切り替える。
既存設定はconfiguration.mdのPlayer登録例を追加する。別サービスで管理したい場合は
playersを設定せず、MPRIS/contrib/systemdのunitを別途導入する。両方を同時に使わない。
Playerプロセス作成失敗/終了は`dfmpc players`で確認する。現在は自動再起動しない。
既存の別bootファイルを使う場合は`systemctl --user edit dfmpd.service`でExecStartを
空にしてから、実行ファイルと`-boot /absolute/path/boot.toml`を指定する。
unitはユーザーログイン後の常駐を想定し、自前のfork/background化は行わない。
linger、D-Bus activation、root権限、既存のセッション変更は要求しない。

MPRISプロセスは再接続を待つが、再生セッションがない間はバス名を持たない。
Pauseでは残り、Stop/最終EOF/障害/切断で消える。停止後の開始はCLIやQuickshellから行う。
新しいバイナリへの更新時のみ`systemctl --user restart`が必要。
アカウント切替は`dfmpc reload`、`dfmpc use INSTANCE`で行い、既存キューのIdentityは維持する。

```sh
dfmpc search "曲名"
dfmpc queue add home ITEM_ID
dfmpc queue play ENTRY_ID
dfmpc status
dfmpc pause
dfmpc resume
dfmpc stop                  # この後のresumeは再生しない
dfmpc play                  # 選択曲を先頭から再生
python3 Core/contrib/development/navidrome-e2e.py --race --managed-player
```

E2Eは専用D-Bus、一時設定、実Navidrome、実mpvを使用し、既定はnull音声。
`--audio`を明示したときだけ実音を出す。日常のDaemonやデスクトップ設定は変更しない。
unitの静的検証と実サービス起動の検証は別。単体・結合テストの成功は、ログイン時起動や
各デスクトップでの受け入れテストを代替しない。

## 日常操作をまとめた構成

新規設定なら、`configure.py --build --managed-mpris --keyring --with-ytdlp --video`
を上記のconfig-dir/bin-dir指定と組み合わせる。`--keyring`は利用者が明示したときだけ
OSのキーリングへ保存する。既存の.envや旧設定から秘密値を自動削除はしない。
詳細は[資格情報](credentials.md)。キーリングを使わない既存の0600設定も互換性を維持する。
動画の代わりに壁紙へ出す場合は`--video`を外し、`--mpvpaper-output DP-1`等を指定する。
対応出力名は利用環境で確認する。mpvpaper/yt-dlpは別途インストールする。
アカウント追加は `dfmpc setup` / `setup add` に対応する。GUI全般の設定保存は未実装。別アカウントは新規instanceで登録する。

```sh
dfmpc albums home --limit 10
dfmpc playlists home
dfmpc play album home ALBUM_ID
dfmpc play playlist home PLAYLIST_ID
dfmpc play 'https://www.youtube.com/watch?v=VIDEO_ID'
dfmpc repeat queue
dfmpc shuffle on
dfmpc queue move ENTRY_ID BEFORE_ENTRY_ID
dfmpc player restart desktop
dfmpc --lang ja status
```

URLは安定した公開ページURLをSourceが解決し、短命URLをQueueに保存しない。
自動選択は一意なimport対応Sourceだけ。複数アカウントなら
`dfmpc play-url videos URL`で明示する。Playlist展開はNavidrome側のみで、yt-dlp側は単曲。
`queue.persist=true`の新規構成は停止状態でキュー/選択/モードを復元する。
保存失敗はstate.persistenceで確認する。サービスは再起動しても勝手に再生しない。

```sh
python3 Core/contrib/development/video-e2e.py --race --user-service \
  --persistent-queue --with-navidrome --stress-cycles 30
# 明示すると実Wayland出力に一時的なテスト壁紙を表示（音声null）
python3 Core/contrib/development/video-e2e.py --race --paper-output DP-1
```

このE2Eの動画は自作の無音fixtureをlocalhostからyt-dlpで解析する。
実YouTubeサイトの動作や可聴音声を検証済みとは扱わない。
systemd試験は専用の一時unitであり、既存のユーザーunitや設定を書き換えない。
Music Presenceは手動でMPRISのDFMPDを選んで確認する。Discord共有は自動有効化しない。
MA/HAは接続先と資格情報が未指定のため、実連携は未検証。

## 残項目の実装（MAを除く）

新規セットアップはFileMetadataもビルド・登録し、`metadata_providers=["file-info"]`
を設定する。無効化は`--no-file-metadata`。既存構成は[Metadata契約](metadata.md)の
登録例を追加し、一度再起動する。Navidromeの新規宣言はsource/metadataだけでよい。
既存のartwork/lyrics宣言もCoreの明示互換チェックで維持する。

```sh
dfmpd -check                       # 読込検証のみ。再生・キーリング・サービス接続なし
dfmpc chapters
dfmpc chapter 2                    # 1始まり。曲変更は世代ガードで拒否
dfmpc metadata --refresh
python3 Core/contrib/development/install-user-service.py --enable
```

最後のコマンドは利用者が実行したときだけ通常のuser unitを導入・enable/startする。
既存unitが異なる場合は上書きしない。独自パスなら--boot/--bin-dirを指定する。
通常環境への自動導入やテスト用アカウントの本番設定への移行は、この開発作業では行わない。
mpvpaper利用時、compositor起動後に必要なら`systemctl --user import-environment WAYLAND_DISPLAY DISPLAY`
で描画環境だけを取り込む。認証情報を含む全環境の一括importはしない。

Music Presenceは兄弟リポジトリ`MPRIS/contrib/music-presence/README.md`の手順に従うMPRIS経由。
DFMPDはDiscord共有・アートワークupload・vendorへの登録を自動で有効化しない。
別のDiscordプラグインやmpv側MPRISを重ねて起動する必要はない。

追加の検証例（音楽を含まないテスト動画を明示する）:

```sh
python3 Core/contrib/development/navidrome-e2e.py --race --managed-player --file-metadata
python3 Core/contrib/development/youtube-e2e.py --race --url 'TEST_VIDEO_URL'
DFMPD_TEST_OS_KEYRING=1 GOWORK=off go -C Core test ./internal/keyring -run TestNativeSecretServiceRoundTrip -v
```

実YouTubeの抽出・配信・デコード、Free Stuff EPの12チャプターと移動/refresh、
実Secret Serviceの専用項目roundtrip、5%音量の実音声バックエンドE2Eは成功した。
音声試験の`--audio`は明示指定時だけ。専用IPC runtimeから実音声サービスのruntimeを分離して接続する。
正常なデバイス出力と、聴感・再ログイン・実Discord表示の確認は区別する。
