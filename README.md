<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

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
- [Queue・アルバム/Playlist再生](docs/queue.md)
- [Quickshell実装への引き渡し](docs/quickshell-client.md)
- [進捗と制約](AGENTS/TODO.md)
- [Linux常用化の仕様・受け入れ計画](docs/daily-use.md)

SDKは公開版 `v0.0.0-20261230133754-df96cfdf902a` に固定し、ローカルreplaceを使わない。
音源・認証情報・設定値はGitに含めない。詳細は各仕様を参照。

Connector accounts can be added with `dfmpc reload` and selected with
`dfmpc use INSTANCE` without daemon restart. `search "title"` and `browse` then
use that default. Queued identities and current playback retain their original
instance. See [runtime configuration](docs/configuration.md#runtime-connectoraccount-switching).

Daily Linux operation: [systemd user services, doctor and CLI setup](docs/development-setup.md).
The Player API exposes session lifetime independently of queue selection;
Stop cannot be undone by Resume. See [Player API](docs/player-api.md).

常用化の[検証記録](docs/daily-use-validation.md)と[Quickshell向け契約](docs/quickshell-client.md)も参照してください。

[Metadata/Chapters契約](docs/metadata.md)には、独立ファイル検査、補完、出典、旧API互換と再生世代付き採用を記載しています。

Account setup without file editing: `dfmpc setup` or `dfmpc setup add`; plugin-defined
forms validate connections, store secrets in the native keyring and apply accounts
without a daemon restart. See [setup commands and recovery](docs/setup-flow.md).

## License

DFMPD-authored software in this repository is licensed under the
GNU Affero General Public License, version 3 or (at your option) any later
version (`AGPL-3.0-or-later`). See [LICENSE](LICENSE) for the version 3 text.

Third-party software and materials retain their own licenses. Running an
external program does not relicense it under this repository's license.

New standalone documentation is intended to use
[CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/) and must carry
an explicit license notice. This policy does not retroactively relicense
existing documentation; files without a separate notice retain this
repository's existing license. Source code and code examples remain under
`AGPL-3.0-or-later` unless explicitly stated otherwise.
