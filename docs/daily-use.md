# Linux常用化の仕様と受け入れ計画

更新: 2026-12-30。未実装の目標を含む。現在の通信契約は各API仕様を参照する。

## 到達目標と範囲

Linuxデスクトップで、ログイン後にサービスを手動起動せず、Navidromeと
yt-dlp経由の動画を同じQueueで扱い、CLIと外部Quickshellから操作できること。
QuickshellのUI実装は別タスク。本作業はその実装に必要な版付き仕様書までを含む。
MAは今回の実装対象から除外する。Music PresenceはMPRIS入力を整備し、共有操作は利用者が選ぶ。
「常用可能」は下記の検証を完了した状態を指し、未検証の実機操作を完了扱いにしない。

## 維持する境界

- カテゴリはSource / Playback / Metadata / Player / ConfigLangの五つ。
  ArtworkとLyricsはMetadataの任意能力へ統合する。現行wireの別カテゴリは
  移行対象であり、文書の分類変更だけで互換性が得られるとは扱わない。
- 一実装は複数能力を持てる。一つの設定済みインスタンスを能力ごとに重複起動しない。
  実装・アカウント付きインスタンス・ランタイムセッションを区別する。
- Queue、再生状態、情報採用、資格情報の仲介、プロセス所有はCoreが担当する。
  サービス認証、検索、抽出、音源解析、OSメディアAPIは各プラグインに残す。
- QueueはSourceインスタンスに束縛されたIdentityと固有Entry IDを保持する。
  URL、認証情報、フィンガープリントをIdentityの代わりにしない。
- クライアント切断で再生を停止しない。変更操作を自動再送しない。
  タイムアウト時の実行結果不明を成功や停止に置き換えない。

## 段階と完了条件

| 段階 | 実装 | 完了条件 |
|---|---|---|
| D0 | 現状確認、仕様、回帰基準 | 既存テストの成否と不足を記録。利用者が指定した必須範囲を固定 |
| D1 | サービス導入、Player起動管理、設定パス | systemd user serviceで起動・停止・再ログイン。MPRIS子プロセスを有限時間で回収 |
| D2 | Queue一般化、Loop/Shuffle、Navidromeブラウズ/Playlist | 複数曲投入・編集・自動送り・停止・アカウント切替をCLIと独立クライアントで検証 |
| D3 | 共通Credentials、Navidromeアカウント管理 | secretを表示せず追加/更新/接続テスト。ロック/欠落/失敗を区別し旧動作を保持 |
| D4 | Metadata能力整理、補完、Chapters、Lyrics整備 | Free Stuffで別MetadataプロバイダーからFLACチャプターを取得しPlayerへ公開 |
| D5 | yt-dlp Source、動画入力、mpv/mpvpaper | 同一Queueから音声/動画を再生。壁紙Playbackを明示選択し停止/終了で回収 |
| D6 | Quickshell向け契約、i18n、追加連携 | 仕様書の例が実Daemonで動作。日本語/英語、機械出力、MPRIS互換性を検証 |
| D7 | 常用受け入れ・修正 | 必須ケース、実音/映像、障害注入、継続運転を実施し残る制約を明記 |

段階は小さな変更で検証する。巨大なSDK再設計を先にすべて実装せず、実プロバイダーを
伴う契約から導入する。2026-12-30に先行実装のcheckpointコミットを承認され、各6リポジトリへ記録した。
追加実装も機能単位のローカルコミットへ記録済み。push/外部リポジトリ作成は行わない。

## systemdとPlayer管理

- dfmpdはforeground。systemd user serviceがDaemonの再起動とcgroup回収を担当する。
- MPRISは独立実行ファイルを維持し、設定したPlayerインスタンスをDaemonが起動・終了する。
  「内蔵」はライフサイクル管理を意味し、D-Bus実装をCoreへ移植することではない。
- 初版はDaemon起動中にヘルパーを保持。MPRIS公開名は既存のsession_activeに従い、
  Pause/曲間は維持、Stop/終端EOF/障害時は解放する。プロセス寿命と公開寿命を分ける。
- Player障害は再生を停止させない。起動失敗/異常終了を状態として公開し、明示再起動を
  用意する。無制限再起動・変更要求再送はしない。
- Core管理と独立systemdユニットを同時に有効にしない。二重MPRIS登録を拒否する。
- サービス停止時はIPC受付停止、Player終了、Playback/Source回収、ソケット削除を有限時間で行う。
  SIGKILL、プロセスグループ離脱、停止しないカーネル処理の保証限界は明記する。
- デスクトップ用unitではgraphical session、Wayland、D-Bus、音声環境への接続を検証する。
  勝手にlingerを有効化しない。インストールは既存設定を上書きせず検証と復旧手順を提供する。

## QueueとNavidrome

- 追加・複数追加・指定位置への挿入・並べ替え・削除・クリア・選択再生を扱う。
  一括変更は検証後にQueueメモリへ原子的に適用し、上限超過による部分投入をしない。
- Queue revisionとexpected_revisionで複数クライアントの更新競合を拒否する。
  一覧ページは同一revisionの観測か確認できる。Entry IDは同一Daemon内で再使用しない。
- PausedでNext/Previousは隣曲をPause状態で読み込み、Stoppedでは選択だけ変更する。
  Playingでは隣曲を再生する。Resolve失敗時は元の状態を保持する。
- 現在曲を削除/clearしてもその再生は継続し、Queueから切り離した現在曲として扱う。
  直接停止はstop。削除で保持すべきSource参照・配送資源を早期解放しない。
- Repeatはoff/track/queue。trackは自然終了だけ反復しNextは進む。queueは端で循環する。
  Stopは反復より優先。失敗曲で無限ループしない。
- ShuffleはEntry IDの巡回順と履歴を持ち、登録順を破壊しない。
  Previousは実際の履歴へ戻る。トグル/途中追加/削除後も現在曲を勝手に切り替えない。
- 永続化はQueue/選択/モードを対象とし、Descriptor・資格情報を保存しない。
  再起動後は停止状態。起動時の自動再生は既定で行わない。破損ファイルは黙って上書きしない。
- Navidromeはartist/album/track階層、検索、Playlist一覧/内容の読み取り、複数追加を優先。
  リモートPlaylist編集は後続。展開後は通常のQueueでありNavidrome専用Queueを作らない。
  ページング途中の変更を完全に検出できないAPIではスナップショット保証を偽装しない。

## Credentialsと複数アカウント

- URL/username/表示名は通常設定。password/API key/access/refresh token/cookieは秘密情報。
  saltは要求ごと生成し、トークン等と共にログへ出さない。
- Coreのcredentials層がopaque credential_refをOS保管先へ対応付ける。
  Linux Secret Serviceを最初に実装し、OS依存部はkeyringアダプターへ分離する。
  Windows Credential Manager/macOS Keychainは同じ契約の後続実装とする。
- クライアントは設定済み状態・置換・削除だけ扱い秘密値を読み戻さない。
  入力は対話か明示的なstdin。argv・通常ログ・JSON状態へ含めない。
- ロック、未登録、バックエンド不在、対話必須、拒否を区別し、平文へ暗黙フォールバックしない。
- 秘密値保存、設定保存、接続有効化は別段階。失敗時は旧セッションを保持し、保存済みと
  有効中を明示する。ConfigLangは参照を処理し、secret取得を担当しない。
- 同一アカウントの資格情報更新と別アカウントへの変更を区別する。
  キュー/現在曲/進行中要求が参照するインスタンスIDの意味を黙って変更しない。

## Metadataと情報配送

- Basic/Credits/Artwork/Lyrics/Chapters/Identificationを独立能力とし、必須一式にしない。
- SubjectとProviderを分離する。別プロバイダーへの入力は明示的な外部ID/照合条件/
  host管理の読取専用リソース。元の認証URLを無制限に渡さない。
- Sourceの音源検査用読み取りと再生用Resolveを分離。バイト数/期限/並行数を制限する。
- 観測と採用を分け、出典/取得時刻/リビジョンを保持する。未対応/未発見/障害/空/値を区別。
- 基本情報はフィールド単位、歌詞文書とチャプター集合は整合した単位で採用する。
  時間軸一致を確認できない別版の同期歌詞/Chaptersを自動混合しない。
- 現在曲概要と情報APIは同じ採用結果を参照。画像/歌詞全文は別の上限付き取得とする。
  情報更新は情報revisionを進め、再生generationを偽って更新しない。
- Lyricsは原文/全文読み仮名/翻訳を並列レイヤーに保持。歌唱担当、同期cue、言語を保持する。
  UIの描画方式をCoreへ持ち込まない。候補照合はQueueのIdentityを置換しない。

## yt-dlpと動画Playback

- yt-dlpはSource側で起動し、Core/mpvの暗黙抽出へ依存しない。
  外部公開URL/安定した動画IDと短命の配信Descriptorを区別する。
- 初版は明示したURLの登録と再生。無制限Playlist展開/全対応サイト探索をしない。
  明示インスタンス優先、URL振り分けは検証済みの対応範囲だけで決定する。
- Cookieはアカウントごとのsecretとして扱う。ブラウザーcookieの自動取得は既定で行わない。
  TLSを検証し、診断のURL/headers/cookiesを公開しない。抽出は期限/出力/子プロセスを制限する。
- 音声/動画を単一ストリームで供給できる形式を初期経路とする。
  分離DASH入力が必要なら複数トラックDescriptorを版付き能力として追加し、偽の単一URLにしない。
- mpvpaperはmpvに代わって選択するPlayback。一つの再生セッションが動画と音声を所有する。
  独立mpvとの二重再生/同期は範囲外。対応Wayland compositor/outputが必要。
- 壁紙用のauto-stop/auto-pause/loopを勝手に有効化しない。Coreの停止/反復と競合させない。
  outputと映像モードはインスタンス設定。Wayland切断/出力消失を正常再生として偽装しない。
- 実試験は利用者提供または利用を許可された音源/動画を使用する。

## 設定とi18n

- bootは固定TOML、その他は選択したConfigLang。既存の明示フィールドだけのCLI上書きを維持。
- 実行ファイルは明示的なパス/登録名で解決。bare commandのPATH検索と相対パスを仕様で区別し、
  shell/環境変数/tilde展開を行わない。無関係な引数のパス解釈をしない。
- 追加言語より先に導入/検証/接続テスト/保存と反映の分離を完成させる。
  GUI用設定スキーマと秘密値の非公開を維持する。
- 初版の表示言語は日本語と英語。locale優先順位は明示指定、LC_ALL、LC_MESSAGES、LANG、英語。
  未知localeは英語へフォールバック。JSONキー/エラーコード/能力名を翻訳しない。
- UIへエラーcodeと安全な引数を返し、翻訳は各クライアントが行えるようにする。
  Providerの任意エラー文や楽曲の原文を翻訳辞書へ混ぜない。

## Quickshellへの引き渡し

Core/docs以下に版付き契約を置き、最低限次を含める。
接続先、64 KiB framing、期限、JSON-RPCのID/notification、初期snapshotと購読、
boot_id/revision/generation、切断時の再同期、操作結果不明と再送禁止、位置補間、
Queueページングと競合、検索/ブラウズ/Playlist、現在曲情報とchunk取得、
資格情報を返さない設定操作、翻訳code、実行可能な要求例、mock/契約テスト。
MPRISを詳細歌詞・設定の代用にしない。Quickshellは公開APIだけを利用する。

## 追加連携

- Music Presence: LinuxではまずMPRIS経由で検証する。認識名・曲情報・位置・画像を確認し、
  MPRIS実装があるだけでDiscord上の表示まで検証済みとはしない。
- MA: URL受信再生とMetadataによる指定Source厳密検索を区別する。
  曖昧な候補の自動選択をしない。最初にHA経由と専用providerの保守/導入範囲を比較し、
  実サーバーで確認可能な最小経路を選ぶ。MA側QueueとDFMPD Queueの所有権を混ぜない。
  未指定のHA/MA資格情報や公開ネットワーク設定はPENDINGへ記録する。

## 検証ゲート

各ModuleでGOWORK=offのtest/race/vet/buildとgit diff --checkを実施する。
最初は決定的なfixture/同期による異常系、次に実プロセス、最後に利用者環境を検証する。

- Navidrome複数インスタンス、検索/アルバム/PlaylistからQueue/再生/seek/音量。
- Pause/Stop/EOF/Next/Previous/Repeat/Shuffle、編集中の現在曲、重複登録、複数クライアント。
- タイムアウト後の遅延結果、Source障害、Playback crash、Player crash、再接続、秘密値非漏洩。
- Artwork/Lyrics/Chaptersとmetadata更新の一貫性。Free Stuffにないmulti-vocal/読みは別fixture。
- 実mpv音声/動画とmpvpaper表示、systemd起動/停止/再ログイン、MPRIS公開と解放。
- ja/enの人向け表示とlocale非依存JSON。Quickshell契約例の実Daemon検証。
- 混在Queueの反復/長時間運転でプロセス数、FD、キャッシュ/メモリが増え続けないこと。

null音声・private D-Busでの成功と実デスクトップでの受け入れを分けて記録する。
実音/表示/再ログインが未確認なら常用受け入れ未完了と報告する。

## 参照

- mpvpaper: https://github.com/GhostNaN/mpvpaper
- yt-dlp: https://github.com/yt-dlp/yt-dlp
- Music PresenceのOS連携要件: https://github.com/ungive/discord-music-presence/blob/master/documentation/support-template.md
- MA Home Assistant Player: https://github.com/music-assistant/server/tree/dev/music_assistant/providers/hass_players

## 実装記録

- D0: 既存5リポジトリはclean。Core/SDK/MPVは未pushコミット各1、Navidrome/MPRISはローカルのみ。
  SDKの通常テスト成功。Coreの通常テストはsocket制限のない環境で成功。
  Sandbox内ではUnix socketのsetsockopt拒否により失敗するため、製品不具合と区別する。
- D1のプロセス管理: 設定済みPlayerの起動、状態一覧、有限のgroup回収を実装。
  初期化RPCを偽装せず、起動失敗/終了は再生に波及させない。
  実Navidrome/実mpv/private D-Bus/race/null音声でCore管理MPRIS経路のE2E成功。
  実デスクトップのservice導入/再ログイン/実音は未確認。
- D6の引き渡し資料: docs/quickshell-client.mdに現行API、未実装機能、例とUI側テストを記載。
  将来のQueue/Metadata契約を実装した際は資料と契約テストも更新する。
- D2: Queue batch/move/clear/CAS、paused/stopped navigation、repeat/shuffle/history、
  identity-only persistence、Navidrome hierarchy/Playlist expansionを実装。実アルバム投入を検証。
- D3: Core CredentialsとLinux Secret Service、参照設定、stdin CLI、明示reloadを実装。
  専用D-Busの作成/更新/削除/ロック/競合テストと秘密値非公開を検証。通常ログインの個人資格情報は未読・未変更。
- D5: 独立YTDLP Sourceと動画/mpvpaperを実装。実yt-dlpで自作localhost動画を解析し、
  mpv null再生と実Wayland mpvpaper描画（音声null）を検証。実YouTubeサイトは未検証。
- D6: Quickshell仕様、ja/en CLI、MPRIS Loop/Shuffleと明示Player再起動を実装・検証。
  Music Presence/MAの実連携は未検証。
- D7: 専用systemd user unitのSIGKILL再起動、stale socket回復、停止状態のQueue復元、
  混在Queueの30回操作（FD 22→22）を検証。可聴音/通常ログイン/長時間運転は未完了。
- D4: MetadataへのArtwork/Lyrics能力統合、明示互換、独立FileMetadata Inspector、
  元ファイル検査リソース、補完/出典/キャッシュ/世代付き非同期採用を実装。
  Free Stuff EPで12チャプターと移動/refreshを検証。Lyricsの読み/翻訳/Agent/cueを検証。
- D5追加受け入れ: 実YouTubeの抽出からmpv映像デコード/操作/Queue/回収まで成功（音楽なし動画、null出力）。
- D3追加受け入れ: 実Secret Serviceで個人情報と無関係な専用項目の作成/read/delete成功。既存資格情報は未読。
- D1/D7: 専用設定の全ビルド、dfmpd -check、実unit静的検証、実音声バックエンド5%出力E2E成功。
  Metadata込み混在100回操作でFD 26→26。Music Presence向けMPRIS入力契約/desktop identityも整備。
- MAは除外。再ログイン/聴感/通常アカウント導入/実Discord表示は外部・手動受け入れとして残す。
  指紋照合/CUESHEET/追加形式等の将来機能を、今回の常用範囲の実装済みと扱わない。

実行済みのコマンドと検証限界は[daily-use-validation.md](daily-use-validation.md)に記録する。
