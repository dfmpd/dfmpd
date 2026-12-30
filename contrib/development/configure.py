#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 dot-1245
# SPDX-License-Identifier: AGPL-3.0-or-later

"""Create private development configuration; never install into HOME implicitly."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import sys
import uuid

ROOT = Path(__file__).resolve().parents[3]


def settings(path):
    if not path.is_file() or path.stat().st_mode & 0o777 != 0o600 or path.stat().st_size > 65536:
        raise ValueError('credentials must be a regular 0600 file, at most 64 KiB')
    values = {}
    for line in path.read_text().splitlines():
        line = line.strip()
        if not line or line.startswith('#'):
            continue
        if line.startswith('export '):
            line = line[7:]
        key, value = line.split('=', 1)
        key, value = key.strip(), value.strip()
        if key in values:
            raise ValueError('duplicate credentials key')
        if value.startswith('"'):
            value = json.loads(value)
        elif value.startswith("'") and value.endswith("'"):
            value = value[1:-1]
        values[key] = value
    result = {'server': values['NAVIDROME_URL']}
    if values.get('NAVIDROME_API_KEY'):
        result['api_key'] = values['NAVIDROME_API_KEY']
    else:
        result.update(username=values['NAVIDROME_USERNAME'], password=values['NAVIDROME_PASSWORD'])
    return result


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--config-dir', type=Path, default=ROOT / 'run' / 'config')
    parser.add_argument('--bin-dir', type=Path, default=ROOT / 'bin')
    parser.add_argument('--env', type=Path, default=ROOT / '.env')
    parser.add_argument('--second-env', type=Path)
    parser.add_argument('--build', action='store_true')
    parser.add_argument('--managed-mpris', action='store_true', help='launch the MPRIS Player from dfmpd; do not also enable its separate service')
    parser.add_argument('--with-ytdlp', action='store_true')
    parser.add_argument('--file-metadata', action=argparse.BooleanOptionalAction, default=True, help='include the original-file Metadata inspector')
    parser.add_argument('--keyring', action='store_true', help='store account secrets with secret-tool; settings contain references only')
    parser.add_argument('--video', action='store_true', help='show video with the mpv backend')
    parser.add_argument('--mpvpaper-output', help='use mpvpaper as the selected Playback on this Wayland output')
    parser.add_argument('--no-queue-persistence', action='store_true')
    args = parser.parse_args()
    created_files = []
    stored_refs = []
    try:
        accounts = {'home': settings(args.env)}
        if args.second_env:
            accounts['second'] = settings(args.second_env)
        if args.video and args.mpvpaper_output:
            raise ValueError('select mpv video or mpvpaper, not both')
        config = args.config_dir.resolve()
        binary = args.bin_dir.resolve()
        names = ['boot.toml', 'plugins.toml', 'dfmpd.toml', *[key + '.toml' for key in accounts]]
        if args.with_ytdlp:
            names.append('videos.toml')
        if any((config / name).exists() for name in names):
            raise ValueError('refusing to overwrite existing configuration; choose another --config-dir')
        config.mkdir(mode=0o700, parents=True, exist_ok=True)
        if config.stat().st_mode & 0o777 != 0o700:
            raise ValueError('configuration directory must have mode 0700')
        binary.mkdir(parents=True, exist_ok=True)
        if args.build:
            env = dict(os.environ, GOWORK='off')
            for repo, commands in [('Core', ['dfmpd', 'dfmpc', 'dfmpd-configlang-toml']), ('MPV', ['dfmpd-playback-mpv']), ('Navidrome', ['dfmpd-navidrome']), ('MPRIS', ['dfmpd-mpris'])]:
                for command in commands:
                    subprocess.run(['go', 'build', '-o', str(binary / command), './cmd/' + command], cwd=ROOT / repo, env=env, check=True)
            if args.file_metadata:
                subprocess.run(['go', 'build', '-o', str(binary / 'dfmpd-metadata-file'), './cmd/dfmpd-metadata-file'], cwd=ROOT / 'FileMetadata', env=env, check=True)
            if args.with_ytdlp:
                subprocess.run(['go', 'build', '-o', str(binary / 'dfmpd-source-ytdlp'), './cmd/dfmpd-source-ytdlp'], cwd=ROOT / 'YTDLP', env=env, check=True)

        def write(name, text):
            with open(config / name, 'x', opener=lambda path, flags: os.open(path, flags, 0o600)) as f:
                created_files.append(config / name)
                f.write(text)

        registration = '[implementations.mpv]\nkind="playback"\nexecutable=' + json.dumps(str(binary / 'dfmpd-playback-mpv')) + '\nexpected_name="dfmpd-playback-mpv"\n[instances.output]\nimplementation="mpv"\n'
        playback_args = ['-backend', 'mpvpaper', '-output', args.mpvpaper_output] if args.mpvpaper_output else (['-video'] if args.video else [])
        registration += 'args=' + json.dumps(playback_args) + '\n'
        registration += '[implementations.library]\nkind="connector"\nexecutable=' + json.dumps(str(binary / 'dfmpd-navidrome')) + '\nexpected_name="dfmpd-navidrome"\n[implementations.library.categories]\nsource=1\nmetadata=1\n'
        for instance, account in accounts.items():
            references = {}
            if args.keyring:
                for field in ('password', 'api_key'):
                    if field not in account:
                        continue
                    ref = uuid.uuid4().hex
                    attrs = ['application', 'dfmpd', 'instance', instance, 'credential_ref', ref]
                    # secret-tool is libsecret's interactive setup client. The daemon
                    # itself never unlocks a collection or displays a prompt.
                    stored_refs.append(attrs)
                    subprocess.run(['secret-tool', 'store', '--label=DFMPD ' + instance, *attrs],
                                   input=account[field], text=True, stdout=subprocess.DEVNULL,
                                   stderr=subprocess.DEVNULL, timeout=60, check=True)
                    references[field] = ref
                    del account[field]
            write(instance + '.toml', ''.join(key + '=' + json.dumps(value) + '\n' for key, value in account.items()))
            registration += '[instances.' + instance + ']\nimplementation="library"\nconfig="' + instance + '.toml"\n'
            if references:
                registration += '[instances.' + instance + '.credentials]\n' + ''.join(key + '=' + json.dumps(value) + '\n' for key, value in references.items())
        if args.managed_mpris:
            registration += '[implementations.mpris]\nkind="player"\nexecutable=' + json.dumps(str(binary / 'dfmpd-mpris')) + '\nexpected_name="dfmpd-mpris"\n[instances.desktop]\nimplementation="mpris"\nargs=[]\n'
        connectors = list(accounts)
        if args.file_metadata:
            registration += '[implementations.fileinfo]\nkind="connector"\nexecutable=' + json.dumps(str(binary / 'dfmpd-metadata-file')) + '\nexpected_name="dfmpd-metadata-file"\n[implementations.fileinfo.categories]\nmetadata=1\n[instances.file-info]\nimplementation="fileinfo"\n'
            connectors.append('file-info')

        if args.with_ytdlp:
            registration += '[implementations.video]\nkind="connector"\nexecutable=' + json.dumps(str(binary / 'dfmpd-source-ytdlp')) + '\nexpected_name="dfmpd-source-ytdlp"\n[implementations.video.categories]\nsource=1\nmetadata=1\n[instances.videos]\nimplementation="video"\nconfig="videos.toml"\n'
            write('videos.toml', 'executable="yt-dlp"\n')
            connectors.append('videos')
        write('plugins.toml', registration)
        players = 'players=["desktop"]\n' if args.managed_mpris else ''
        queue = '' if args.no_queue_persistence else '\n[queue]\npersist=true\n'
        metadata_config = 'metadata_providers=["file-info"]\n' if args.file_metadata else ''
        write('dfmpd.toml', 'allow_unavailable_connectors=true\n' + metadata_config + players + 'connectors=' + json.dumps(connectors) + '\n[playback]\ninstance="output"\n' + queue)
        write('boot.toml', 'version=1\n[configlang]\nexecutable=' + json.dumps(str(binary / 'dfmpd-configlang-toml')) + '\n[files]\nplugins="plugins.toml"\ndaemon="dfmpd.toml"\n')
        print('Private configuration created:', config)
        print('Start:', binary / 'dfmpd', '-boot', config / 'boot.toml')
        return 0
    except (Exception, KeyboardInterrupt) as error:
        for path in reversed(created_files):
            try:
                path.unlink()
            except OSError:
                pass
        for attrs in stored_refs:
            try:
                subprocess.run(['secret-tool', 'clear', *attrs], stdout=subprocess.DEVNULL,
                               stderr=subprocess.DEVNULL, timeout=5, check=True)
            except (OSError, subprocess.SubprocessError):
                print('A newly created credential may need removal from the OS keyring.', file=sys.stderr)
        # Do not print exception values: parse/HTTP diagnostics may contain secrets.
        print('Configuration setup failed (' + type(error).__name__ + '); existing files are not overwritten.', file=sys.stderr)
        return 1


if __name__ == '__main__':
    sys.exit(main())
