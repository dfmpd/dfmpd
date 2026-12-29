# Linux user serviceと開発環境

SDKの新APIは未公開のため、現時点ではCore/SDK/MPV/Navidrome/MPRISを同じ親ディレクトリへ置く。
各リポジトリは独立Git。開発用replaceは隣接SDKを参照する。公開済みSDKだけで
新機能をビルドできるとはまだ主張しない。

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
GUI設定保存やアカウント追加ウィザードは未実装。別アカウントは新規instanceで登録する。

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
