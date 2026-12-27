#!/usr/bin/env python3
"""Create private development configuration; never install into HOME implicitly."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import sys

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
    args = parser.parse_args()
    try:
        accounts = {'home': settings(args.env)}
        if args.second_env:
            accounts['second'] = settings(args.second_env)
        config = args.config_dir.resolve()
        binary = args.bin_dir.resolve()
        names = ['boot.toml', 'plugins.toml', 'dfmpd.toml', *[key + '.toml' for key in accounts]]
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

        def write(name, text):
            with open(config / name, 'x', opener=lambda path, flags: os.open(path, flags, 0o600)) as f:
                f.write(text)

        registration = '[implementations.mpv]\nkind="playback"\nexecutable=' + json.dumps(str(binary / 'dfmpd-playback-mpv')) + '\nexpected_name="dfmpd-playback-mpv"\n[instances.output]\nimplementation="mpv"\n'
        registration += '[implementations.library]\nkind="connector"\nexecutable=' + json.dumps(str(binary / 'dfmpd-navidrome')) + '\nexpected_name="dfmpd-navidrome"\n[implementations.library.categories]\nsource=1\nmetadata=1\nartwork=1\nlyrics=1\n'
        for instance, account in accounts.items():
            write(instance + '.toml', ''.join(key + '=' + json.dumps(value) + '\n' for key, value in account.items()))
            registration += '[instances.' + instance + ']\nimplementation="library"\nconfig="' + instance + '.toml"\n'
        write('plugins.toml', registration)
        write('dfmpd.toml', 'connectors=' + json.dumps(list(accounts)) + '\n[playback]\ninstance="output"\n')
        write('boot.toml', 'version=1\n[configlang]\nexecutable=' + json.dumps(str(binary / 'dfmpd-configlang-toml')) + '\n[files]\nplugins="plugins.toml"\ndaemon="dfmpd.toml"\n')
        print('Private configuration created:', config)
        print('Start:', binary / 'dfmpd', '-boot', config / 'boot.toml')
        return 0
    except Exception as error:
        # Do not print exception values: parse/HTTP diagnostics may contain secrets.
        print('Configuration setup failed (' + type(error).__name__ + '); existing files are not overwritten.', file=sys.stderr)
        return 1


if __name__ == '__main__':
    sys.exit(main())
