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
python3 Core/contrib/development/configure.py --build \
  --config-dir "$HOME/.config/dfmpd" --bin-dir "$HOME/.local/bin"
```

複数アカウントは`--second-env /private/second.env`、または別インスタンスIDと0600の
設定ファイルで追加する。既存設定がある場合は生成し直さず、必要なバイナリを各Moduleから
`GOWORK=off go build -o "$HOME/.local/bin/実行ファイル名" ./cmd/実行ファイル名`で更新する。
Coreはdfmpd/dfmpc/dfmpd-configlang-toml、各プラグインは専用実行ファイルをビルドする。
設定に記録した実行ファイルパスも一致させる。

```sh
install -Dm644 Core/contrib/systemd/dfmpd.service "$HOME/.config/systemd/user/dfmpd.service"
install -Dm644 MPRIS/contrib/systemd/dfmpd-mpris.service "$HOME/.config/systemd/user/dfmpd-mpris.service"
systemctl --user daemon-reload
systemctl --user enable --now dfmpd.service dfmpd-mpris.service
$HOME/.local/bin/dfmpc doctor
journalctl --user -u dfmpd.service -u dfmpd-mpris.service -f
```

同じソケットを使用する手動Daemonは先に正常終了する。unitは既定のXDG設定を使用する。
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
python3 Core/contrib/development/navidrome-e2e.py --race
```

E2Eは専用D-Bus、一時設定、実Navidrome、実mpvを使用し、既定はnull音声。
`--audio`を明示したときだけ実音を出す。日常のDaemonやデスクトップ設定は変更しない。
unitの静的検証と実サービス起動の検証は別。単体・結合テストの成功は、ログイン時起動や
各デスクトップでの受け入れテストを代替しない。
