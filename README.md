# dfmpd

Dot's Freakin Modular Player Daemon

> Everything is a plugin. Except the daemon.  
> The daemon is eternal.

###### Please don't mention MPD anymore. PLEASE.

Want to listen to music? Choose your source, player, UI, keybindings...

And voilà! You've got a perfectly modular music player system.

*(Assuming you can write Go.)*

Linux向けのNavidromeクライアントを実装中。独立Source/Metadata/Artwork/Lyrics
コネクタ、mpv Playback、CLI、状態購読、独立MPRIS Playerを組み合わせて使える。

- [設定と起動](docs/configuration.md)
- [Player・情報取得API](docs/player-api.md)
- [コネクタとプロセス境界](docs/connector.md)
- [CLI](cmd/dfmpc/README.md)
- [進捗と制約](AGENTS/TODO.md)

新SDK公開前の開発版では、隣接するSDKチェックアウトへのreplaceを使用する。
音源・認証情報・設定値はGitに含めない。詳細は各仕様を参照。

Connector accounts can be added with `dfmpc reload` and selected with
`dfmpc use INSTANCE` without daemon restart. `search "title"` and `browse` then
use that default. Queued identities and current playback retain their original
instance. See [runtime configuration](docs/configuration.md#runtime-connectoraccount-switching).

Daily Linux operation: [systemd user services, doctor and CLI setup](docs/development-setup.md).
The Player API exposes session lifetime independently of queue selection;
Stop cannot be undone by Resume. See [Player API](docs/player-api.md).
