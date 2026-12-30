#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 dot-1245
# SPDX-License-Identifier: AGPL-3.0-or-later

"""Opt-in real-library E2E. Never print credentials, URLs, titles, or lyrics.

Uses a private D-Bus and runtime/config directory; does not alter desktop state.
Audio is decoded by real mpv with null output unless --audio is explicit.
"""
import argparse
import json
import os
from pathlib import Path
import select
import shutil
import signal
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[3]


def credentials():
    path = ROOT / '.env'
    if path.stat().st_mode & 0o777 != 0o600:
        raise RuntimeError('credentials file must have mode 0600')
    values = {}
    for line in path.read_text().splitlines():
        line = line.strip()
        if not line or line.startswith('#'):
            continue
        if line.startswith('export '):
            line = line[7:]
        key, value = line.split('=', 1)
        value = value.strip()
        if value.startswith('"'):
            value = json.loads(value)
        elif value.startswith("'") and value.endswith("'"):
            value = value[1:-1]
        values[key.strip()] = value
    result = {'server': values['NAVIDROME_URL']}
    if values.get('NAVIDROME_API_KEY'):
        result['api_key'] = values['NAVIDROME_API_KEY']
    else:
        result.update(username=values['NAVIDROME_USERNAME'], password=values['NAVIDROME_PASSWORD'])
    return result


def write(path, text):
    with open(path, 'x', opener=lambda p, flags: os.open(p, flags, 0o600)) as f:
        f.write(text)


def no_delivery(value):
    if isinstance(value, dict):
        if {'location', 'headers', 'password', 'api_key'} & value.keys():
            raise RuntimeError('private delivery/settings appeared in public data')
        for child in value.values():
            no_delivery(child)
    elif isinstance(value, list):
        for child in value:
            no_delivery(child)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--inside-bus', action='store_true')
    parser.add_argument('--audio', action='store_true')
    parser.add_argument('--race', action='store_true')
    parser.add_argument('--managed-player', action='store_true')
    parser.add_argument('--file-metadata', action='store_true')
    args = parser.parse_args()
    if not args.inside_bus:
        command = ['dbus-run-session', '--', sys.executable, str(Path(__file__).resolve()), '--inside-bus']
        if args.audio:
            command.append('--audio')
        if args.race:
            command.append('--race')
        if args.managed_player:
            command.append('--managed-player')
        if args.file_metadata:
            command.append('--file-metadata')
        return subprocess.call(command)
    stage = 'initialization'
    processes = []
    try:
        settings = credentials()
        with tempfile.TemporaryDirectory(prefix='dfmpd-e2e-') as temporary:
            directory = Path(temporary)
            binary = directory / 'bin'
            binary.mkdir()
            env = dict(os.environ, GOWORK='off')
            if args.race:
                env['GORACE'] = 'halt_on_error=1 atexit_sleep_ms=0'
            stage = 'build'
            if args.file_metadata:
                build = ['go', 'build'] + (['-race'] if args.race else []) + ['-o', str(binary / 'dfmpd-metadata-file'), './cmd/dfmpd-metadata-file']
                subprocess.run(build, cwd=ROOT / 'FileMetadata', env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True)
            for repo, commands in [('Core', ['dfmpd', 'dfmpc', 'dfmpd-configlang-toml']), ('MPV', ['dfmpd-playback-mpv']), ('Navidrome', ['dfmpd-navidrome']), ('MPRIS', ['dfmpd-mpris'])]:
                for command in commands:
                    build = ['go', 'build'] + (['-race'] if args.race else []) + ['-o', str(binary / command), './cmd/' + command]
                    r = subprocess.run(build, cwd=ROOT / repo, env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
                    if r.returncode:
                        raise RuntimeError('build failed: ' + command)
            runtime = directory / 'runtime'
            runtime.mkdir(mode=0o700)
            if args.audio:
                desktop_runtime = Path(env.get('XDG_RUNTIME_DIR', '/nonexistent'))
                if desktop_runtime.is_absolute():
                    env.setdefault('PIPEWIRE_RUNTIME_DIR', str(desktop_runtime))
                    pulse = desktop_runtime / 'pulse/native'
                    if pulse.exists():
                        env.setdefault('PULSE_SERVER', 'unix:' + str(pulse))
            env['XDG_RUNTIME_DIR'] = str(runtime)
            wrapper = directory / 'mpv-wrapper'
            mpv = shutil.which('mpv')
            if not mpv:
                raise RuntimeError('mpv not installed')
            write(wrapper, '#!/bin/sh\nexec ' + json.dumps(mpv) + (' --volume=5' if args.audio else ' --ao=null') + ' "$@"\n')
            wrapper.chmod(0o700)
            registration = '[implementations.mpv]\nkind="playback"\nexecutable=' + json.dumps(str(binary / 'dfmpd-playback-mpv')) + '\nexpected_name="dfmpd-playback-mpv"\n'
            registration += '[instances.output]\nimplementation="mpv"\nargs=["-mpv",' + json.dumps(str(wrapper)) + ']\n'
            registration += '[implementations.library]\nkind="connector"\nexecutable=' + json.dumps(str(binary / 'dfmpd-navidrome')) + '\nexpected_name="dfmpd-navidrome"\n'
            registration += '[implementations.library.categories]\nsource=1\nmetadata=1\nartwork=1\nlyrics=1\n'
            private = directory / 'account.toml'
            write(private, ''.join(key + '=' + json.dumps(value) + '\n' for key, value in settings.items()))
            for instance in ['home', 'second']:
                registration += '[instances.' + instance + ']\nimplementation="library"\nconfig=' + json.dumps(str(private)) + '\n'
            if args.managed_player:
                registration += '[implementations.mpris]\nkind="player"\nexecutable=' + json.dumps(str(binary / 'dfmpd-mpris')) + '\nexpected_name="dfmpd-mpris"\n[instances.desktop]\nimplementation="mpris"\n'
            player_config = 'players=["desktop"]\n' if args.managed_player else ''
            extra = {'file-info'} if args.file_metadata else set()
            if args.file_metadata:
                registration += '[implementations.fileinfo]\nkind="connector"\nexecutable=' + json.dumps(str(binary / 'dfmpd-metadata-file')) + '\nexpected_name="dfmpd-metadata-file"\n[implementations.fileinfo.categories]\nmetadata=1\n[instances.file-info]\nimplementation="fileinfo"\n'

            def daemon_config(ids):
                return player_config + ('metadata_providers=["file-info"]\n' if args.file_metadata else '') + 'connectors=' + json.dumps(ids + sorted(extra)) + '\n[playback]\ninstance="output"\n'

            write(directory / 'plugins.toml', registration)
            write(directory / 'dfmpd.toml', daemon_config(['home', 'second']))
            boot = directory / 'boot.toml'
            write(boot, 'version=1\n[configlang]\nexecutable=' + json.dumps(str(binary / 'dfmpd-configlang-toml')) + '\n[files]\nplugins="plugins.toml"\ndaemon="dfmpd.toml"\n')
            log = open(directory / 'daemon.log', 'wb')
            daemon = subprocess.Popen([str(binary / 'dfmpd'), '-boot', str(boot)], env=env, stdout=subprocess.DEVNULL, stderr=log)
            processes.append(daemon)

            def cli(*command):
                r = subprocess.run([str(binary / 'dfmpc'), '--json', *command], env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=20)
                if r.returncode:
                    raise RuntimeError('CLI failed: ' + command[0])
                result = json.loads(r.stdout)
                no_delivery(result)
                return result

            stage = 'daemon startup'
            socket = runtime / 'dfmpd' / 'control.sock'
            deadline = time.monotonic() + 20
            while not socket.exists():
                if daemon.poll() is not None or time.monotonic() > deadline:
                    raise RuntimeError('daemon failed to start')
                time.sleep(.05)
            instances = cli('sources')
            if {v['id'] for v in instances} != {'home', 'second'}:
                raise RuntimeError('instance registration failed')
            print('PASS: configured connector instances', flush=True)
            stage = 'live connector reload and default selection'
            daemon_pid = daemon.pid
            registration += '[instances.personal]\nimplementation="library"\nconfig=' + json.dumps(str(private)) + '\n'
            (directory / 'plugins.toml').write_text(registration)
            (directory / 'dfmpd.toml').write_text(daemon_config(['home', 'second', 'personal']))
            reloaded = cli('reload')
            if reloaded['added'] != ['personal']:
                raise RuntimeError('live connector addition failed')
            stage = 'select reloaded connector'
            cli('use', 'personal')
            stage = 'default instance search'
            default_page = cli('search', '', '--limit', '1')
            if not default_page['items'] or default_page['items'][0]['reference']['instance_id'] != 'personal' or daemon.pid != daemon_pid:
                raise RuntimeError('runtime source selection failed')
            print('PASS: reload and default account selection without daemon restart', flush=True)

            stage = 'search'
            page = cli('search', 'home', '', '--limit', '20')
            if not page['items']:
                raise RuntimeError('search returned no accessible tracks')
            second = cli('search', 'second', '', '--limit', '1')
            if not second['items'] or second['items'][0]['reference']['instance_id'] != 'second':
                raise RuntimeError('second instance search failed')
            if args.file_metadata:
                stage = 'Free Stuff EP fixture discovery'
                album = None
                offset = 0
                for _ in range(40):
                    albums = cli('albums', 'home', '--offset', str(offset), '--limit', '50')
                    matches = [item for item in albums['items'] if 'free stuff' in item['metadata'].get('title', '').casefold()]
                    if matches:
                        album = matches[0]
                        break
                    offset = albums.get('next_offset')
                    if offset is None:
                        break
                if album is None:
                    raise RuntimeError('Free Stuff EP fixture unavailable')
                page = cli('browse', 'home', '--parent-kind', 'album', '--parent', album['reference']['id'], '--limit', '50')
                if not page['items']:
                    raise RuntimeError('Free Stuff EP has no tracks')
            choices = [v for v in page['items'] if (v['metadata'].get('duration_seconds') or 0) > 30]
            if not choices:
                choices = page['items']
            candidate = choices[0]
            lyrics_layers = 0
            for item in choices[:10]:
                doc = cli('lyrics', 'home', item['reference']['id'])
                if doc['layers']:
                    candidate = item
                    lyrics_layers = len(doc['layers'])
                    break
            track = candidate['reference']['id']
            # Re-run an actual nonempty search before queueing its matching result.
            query = candidate['metadata'].get('title', '')
            searched = cli('search', 'home', query, '--limit', '50')
            matched = [v for v in searched['items'] if v['reference']['id'] == track]
            if not matched:
                raise RuntimeError('selected item could not be found by title search')
            print('PASS: search, paging and instance routing', flush=True)
            stage = 'queue and subscription'
            added = cli('queue', 'add', 'home', track)
            entry = added['entries'][0]['entry_id']
            cli('queue', 'add', 'home', track)
            cli('queue', 'add', 'second', track)
            stage = 'referenced account removal protection'
            (directory / 'dfmpd.toml').write_text(daemon_config(['second', 'personal']))
            rejected = subprocess.run([str(binary / 'dfmpc'), '--json', 'reload'], env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=35)
            if rejected.returncode == 0 or {v['id'] for v in cli('instances')} != {'home', 'second', 'personal'} | extra:
                raise RuntimeError('referenced account was removed')
            (directory / 'dfmpd.toml').write_text(daemon_config(['home', 'second', 'personal']))
            print('PASS: queue references prevent account replacement/removal', flush=True)
            queue = cli('queue', 'list', '--limit', '2')
            if queue['total'] != 3 or queue['next_offset'] != 2:
                raise RuntimeError('queue duplicates/paging failed')
            stage = 'Queue subscription'
            watcher = subprocess.Popen([str(binary / 'dfmpc'), '--json', 'watch'], env=env, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, bufsize=0)
            processes.append(watcher)
            pending = bytearray()

            def event(timeout=10):
                deadline = time.monotonic() + timeout
                while b'\n' not in pending:
                    if not select.select([watcher.stdout], [], [], max(0, deadline - time.monotonic()))[0]:
                        raise RuntimeError('event timeout')
                    chunk = os.read(watcher.stdout.fileno(), 65536)
                    if not chunk:
                        raise RuntimeError('subscription disconnected')
                    pending.extend(chunk)
                line, _, rest = pending.partition(b'\n')
                pending[:] = rest
                value = json.loads(line)
                no_delivery(value)
                return value

            initial = event()
            stage = 'initial volume'
            cli('volume', '5' if args.audio else '20')
            stage = 'initial real playback'
            cli('queue', 'play', entry)

            def playing(timeout=25):
                deadline = time.monotonic() + timeout
                while time.monotonic() < deadline:
                    s = cli('state')
                    if s['state'] == 'playing' and s.get('position_seconds') is not None:
                        return s
                    if s['state'] == 'failed':
                        raise RuntimeError('playback failed')
                    time.sleep(.1)
                raise RuntimeError('playback did not start')

            state = playing()
            if args.audio:
                stage = 'real audio backend'
                import socket as unix_socket
                endpoint = next(runtime.glob('dfmpd-*/ipc'))
                with unix_socket.socket(unix_socket.AF_UNIX) as peer:
                    peer.settimeout(5)
                    peer.connect(str(endpoint))
                    peer.sendall(b'{"command":["get_property","current-ao"],"request_id":201}\n')
                    for line in peer.makefile('rb'):
                        reply = json.loads(line)
                        if reply.get('request_id') == 201:
                            if reply.get('error') != 'success' or reply.get('data') in ('', 'null', None):
                                raise RuntimeError('real audio backend not active')
                            break
                print('PASS: actual audio backend active at 5 percent; listening not verified', flush=True)
            stage = 'source switch during playback'
            cli('use', 'home')
            cli('use', 'personal')
            after_switch = cli('state')
            if after_switch['boot_id'] != state['boot_id'] or after_switch['generation'] != state['generation'] or after_switch.get('current') != state.get('current'):
                raise RuntimeError('source switch changed current playback')
            print('PASS: account selection preserves current playback and queue', flush=True)

            update = event()
            if update['revision'] <= initial['revision']:
                raise RuntimeError('event revisions did not advance')
            print('PASS: queue -> private delivery -> real mpv playback -> events', flush=True)
            stage = 'metadata/artwork/lyrics'
            cli('metadata')
            images = cli('artwork')
            if images['items']:
                r = subprocess.run([str(binary / 'dfmpc'), 'artwork', 'save', str(directory / 'cover')], env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=20)
                if r.returncode or not (directory / 'cover').stat().st_size:
                    raise RuntimeError('artwork save failed')
            lyric_document = cli('lyrics')
            print('PASS: current Metadata/Artwork/Lyrics; layers=' + str(len(lyric_document['layers'])), flush=True)
            if args.file_metadata:
                stage = 'independent original-FLAC Chapters'
                chapters = cli('chapters')
                if chapters['state'] != 'value' or not chapters['chapters'] or chapters['provider_instance'] != 'file-info':
                    raise RuntimeError('independent Chapters unavailable')
                observation = cli('metadata')
                if observation.get('field_providers', {}).get('chapters') != 'file-info':
                    raise RuntimeError('chapter provenance lost')
                deadline = time.monotonic() + 10
                while cli('state').get('information_revision', 0) == 0:
                    if time.monotonic() > deadline:
                        raise RuntimeError('information adoption not published')
                    time.sleep(.05)
                print('PASS: Free Stuff EP original FLAC Chapters from independent Metadata; count=' + str(len(chapters['chapters'])), flush=True)
                before_chapter = cli('state')
                cli('chapter', '2')
                deadline = time.monotonic() + 10
                while True:
                    state = cli('state')
                    if state['generation'] != before_chapter['generation']:
                        raise RuntimeError('chapter seek changed playback generation')
                    if (state.get('position_seconds') or 0) >= chapters['chapters'][1]['start_seconds'] - .5:
                        break
                    if time.monotonic() > deadline:
                        raise RuntimeError('chapter seek not observed')
                    time.sleep(.05)
                refreshed = cli('metadata', '--refresh')
                if refreshed['field_providers'].get('chapters') != 'file-info':
                    raise RuntimeError('explicit information refresh lost provenance')
                if cli('state')['generation'] != before_chapter['generation']:
                    raise RuntimeError('information refresh reloaded playback')
                print('PASS: generation-guarded chapter navigation and explicit metadata refresh', flush=True)


            stage = 'playback controls'
            cli('volume', '5' if args.audio else '20')
            cli('pause')
            if cli('state')['state'] != 'paused':
                raise RuntimeError('pause failed')
            cli('resume')
            cli('seek', '5')
            after = playing()
            deadline = time.monotonic() + 10
            while (after.get('position_seconds') or 0) < 4 and time.monotonic() < deadline:
                time.sleep(.1)
                after = cli('state')
            if (after.get('position_seconds') or 0) < 4:
                raise RuntimeError('seek did not take effect')
            cli('next')
            playing()
            cli('previous')
            playing()
            print('PASS: volume/pause/resume/seek/next/previous', flush=True)
            def paused_navigation():
                deadline = time.monotonic() + 10
                while True:
                    state = cli('state')
                    if state['state'] == 'playing':
                        raise RuntimeError('paused navigation resumed playback')
                    if state['state'] == 'paused':
                        return state
                    if state['state'] != 'loading' or time.monotonic() > deadline:
                        raise RuntimeError('paused navigation did not settle')
                    time.sleep(.05)

            stage = 'paused Next navigation'
            first = cli('state')['current']['entry_id']
            cli('pause')
            cli('next')
            paused_navigation()
            stage = 'paused Previous navigation'
            cli('previous')
            if paused_navigation()['current']['entry_id'] != first:
                raise RuntimeError('paused Previous lost history')
            stage = 'stopped Next/Previous selection'
            cli('stop')
            cli('next')
            if cli('state')['state'] != 'idle' or cli('state')['session_active']:
                raise RuntimeError('stopped navigation started playback')
            cli('previous')
            cli('play')
            playing()
            stage = 'shuffle history'
            cli('shuffle', 'on')
            cli('next')
            playing()
            cli('previous')
            if playing()['current']['entry_id'] != first:
                raise RuntimeError('shuffle Previous ignored actual history')
            cli('shuffle', 'off')
            cli('repeat', 'track')
            modes = cli('queue', 'modes')
            if modes['repeat'] != 'track' or modes['shuffle']:
                raise RuntimeError('queue modes not retained')
            cli('repeat', 'off')
            print('PASS: paused/stopped navigation, shuffle history and repeat mode', flush=True)
            stage = 'Source process crash and explicit recovery'
            cli('pause')
            before_ids = [v['entry_id'] for v in cli('queue', 'list')['entries']]
            children = set()
            for task in Path('/proc', str(daemon.pid), 'task').iterdir():
                try:
                    children.update((task / 'children').read_text().split())
                except FileNotFoundError:
                    pass
            victims = []
            for child in children:
                try:
                    if Path('/proc', child, 'exe').resolve() == binary / 'dfmpd-navidrome':
                        victims.append(int(child))
                except FileNotFoundError:
                    pass
            if len(victims) != 3:
                raise RuntimeError('could not identify only owned Source processes')
            for pid in victims:
                os.kill(pid, signal.SIGKILL)
            deadline = time.monotonic() + 10
            while any(v['healthy'] for v in cli('instances') if v['id'] not in extra):
                if time.monotonic() > deadline:
                    raise RuntimeError('Source crash not observed')
                time.sleep(.05)
            if daemon.poll() is not None or [v['entry_id'] for v in cli('queue', 'list')['entries']] != before_ids:
                raise RuntimeError('Source crash lost daemon or queue')
            cli('reload')
            if not all(v['healthy'] for v in cli('instances')) or [v['entry_id'] for v in cli('queue', 'list')['entries']] != before_ids:
                raise RuntimeError('Source reload changed queue or failed recovery')
            cli('resume')
            playing()
            print('PASS: killed Source processes retain daemon/Queue; explicit reload recovers', flush=True)
            stage = 'MPRIS'
            mpris = None
            if args.managed_player:
                if cli('players') != [{'instance_id': 'desktop', 'state': 'running'}]:
                    raise RuntimeError('daemon-managed Player not started')
            else:
                mpris = subprocess.Popen([str(binary / 'dfmpd-mpris')], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
                processes.append(mpris)

            def playerctl(*command, check=True):
                r = subprocess.run(['playerctl', '-p', 'dfmpd', *command], env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=20)
                if check and r.returncode:
                    raise RuntimeError('MPRIS command failed')
                return r

            deadline = time.monotonic() + 10
            while time.monotonic() < deadline:
                r = playerctl('status', check=False)
                if r.returncode == 0 and r.stdout.strip() == b'Playing':
                    break
                if mpris is not None and mpris.poll() is not None:
                    raise RuntimeError('MPRIS exited')
                time.sleep(.1)
            else:
                raise RuntimeError('MPRIS not available')
            playerctl('loop', 'Playlist')
            playerctl('shuffle', 'On')
            deadline = time.monotonic() + 5
            while True:
                modes = cli('queue', 'modes')
                if modes['repeat'] == 'queue' and modes['shuffle']:
                    break
                if time.monotonic() > deadline:
                    raise RuntimeError('MPRIS loop/shuffle not applied')
                time.sleep(.05)
            playerctl('loop', 'None')
            playerctl('shuffle', 'Off')
            if args.managed_player:
                cli('player', 'restart', 'desktop')
                deadline = time.monotonic() + 10
                while playerctl('status', check=False).stdout.strip() != b'Playing':
                    if time.monotonic() > deadline:
                        raise RuntimeError('explicit Player restart failed')
                    time.sleep(.05)
                playing()
            print('PASS: MPRIS loop/shuffle and explicit managed Player restart', flush=True)
            playerctl('pause')
            deadline = time.monotonic() + 5
            while cli('state')['state'] != 'paused':
                if time.monotonic() > deadline:
                    raise RuntimeError('MPRIS pause failed')
                time.sleep(.05)
            playerctl('play')
            playing()
            playerctl('position', '7')
            playerctl('volume', '0.05' if args.audio else '0.15')
            playerctl('metadata')
            if abs((cli('state').get('volume_percent') or 0) - (5 if args.audio else 15)) > 1:
                raise RuntimeError('MPRIS volume was not applied')
            if images['items']:
                deadline = time.monotonic() + 10
                while time.monotonic() < deadline:
                    art = playerctl('metadata', '--format', '{{mpris:artUrl}}', check=False)
                    if art.returncode == 0 and art.stdout.strip().startswith(b'file://'):
                        break
                    time.sleep(.1)
                else:
                    raise RuntimeError('MPRIS artwork was not published')
            duplicate = subprocess.run([str(binary / 'dfmpd-mpris')], env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=5)
            if duplicate.returncode == 0:
                raise RuntimeError('duplicate MPRIS owner accepted')
            print('PASS: MPRIS discovery/metadata/play/pause/seek/volume', flush=True)
            stage = 'MPRIS stop/unpublish and Resume contract'
            playerctl('stop')
            deadline = time.monotonic() + 10
            while playerctl('status', check=False).returncode == 0:
                if time.monotonic() > deadline:
                    raise RuntimeError('stopped session stayed published')
                time.sleep(.05)
            cli('resume')
            stopped = cli('state')
            if stopped['state'] != 'idle' or stopped['session_active']:
                raise RuntimeError('Resume undid Stop')
            cli('play')
            restarted = playing()
            if (restarted.get('position_seconds') or 0) > 3:
                raise RuntimeError('Play did not restart stopped track from beginning')
            deadline = time.monotonic() + 10
            while playerctl('status', check=False).stdout.strip() != b'Playing':
                if time.monotonic() > deadline:
                    raise RuntimeError('new session did not republish')
                time.sleep(.05)
            print('PASS: Stop unpublishes, Resume stays stopped, Play restarts and republishes', flush=True)

            stage = 'natural end advance'
            state = cli('state')
            duration = state.get('duration_seconds')
            if duration and duration > 10:
                old_entry = state['current']['entry_id']
                cli('seek', str(duration - 1))
                deadline = time.monotonic() + 20
                while time.monotonic() < deadline:
                    state = cli('state')
                    if state.get('current', {}).get('entry_id') != old_entry and state['state'] == 'playing':
                        break
                    time.sleep(.1)
                else:
                    raise RuntimeError('natural end did not advance queue')
                print('PASS: natural end advances queue once', flush=True)
            stage = 'shutdown'
            stage = 'hierarchy and collection playback'
            albums = cli('albums', 'home', '--limit', '1')
            cli('artists', 'home', '--limit', '1')
            playlists = cli('playlists', 'home', '--limit', '1')
            if not albums['items']:
                raise RuntimeError('live library has no browsable album')
            album = albums['items'][0]['reference']
            tracks = cli('browse', 'home', '--parent-kind', 'album', '--parent', album['id'], '--limit', '2')
            if not tracks['items'] or any(item['reference']['kind'] != 'track' for item in tracks['items']):
                raise RuntimeError('album children missing')
            cli('play', 'album', 'home', album['id'])
            playing()
            if playlists['items']:
                cli('browse', 'home', '--parent-kind', 'playlist', '--parent', playlists['items'][0]['reference']['id'], '--limit', '2')
            print('PASS: live artists/albums/playlists, album children and collection playback', flush=True)
            stage = 'shutdown'
            current = cli('state')['current']['identity']
            cli('queue', 'clear')
            if cli('queue', 'list')['total'] != 0 or cli('state')['current']['identity'] != current:
                raise RuntimeError('queue clear lost current playback')
            cli('stop')
            cli('play')
            playing()
            cli('stop')
            daemon.send_signal(signal.SIGTERM)
            if daemon.wait(timeout=15) != 0 or socket.exists():
                raise RuntimeError('daemon/socket cleanup failed')
            log.close()
            print('PASS: stop, process cleanup and socket removal', flush=True)
            stage = 'MPRIS reconnection'
            log = open(directory / 'daemon.log', 'ab')
            daemon = subprocess.Popen([str(binary / 'dfmpd'), '-boot', str(boot)], env=env, stdout=subprocess.DEVNULL, stderr=log)
            processes.append(daemon)
            deadline = time.monotonic() + 20
            while not socket.exists():
                if daemon.poll() is not None or time.monotonic() > deadline:
                    raise RuntimeError('daemon restart failed')
                time.sleep(.05)
            if cli('queue', 'list')['total'] != 0 or cli('state')['state'] == 'playing':
                raise RuntimeError('commands replayed or queue silently persisted')
            deadline = time.monotonic() + 5
            while time.monotonic() < deadline:
                if playerctl('status', check=False).returncode != 0:
                    break
                time.sleep(.1)
            else:
                raise RuntimeError('idle daemon remained published after reconnect')
            print('PASS: MPRIS reconnect without replay', flush=True)
            daemon.send_signal(signal.SIGTERM)
            if daemon.wait(timeout=15) != 0:
                raise RuntimeError('restarted daemon cleanup failed')
            log.close()
            print('E2E passed; output=' + ('system audio' if args.audio else 'null audio'), flush=True)
            return 0
    except Exception:
        print('E2E failed during: ' + stage + ' (private diagnostics suppressed)', file=sys.stderr)
        return 1
    finally:
        for process in reversed(processes):
            if process.poll() is None:
                process.terminate()
                try:
                    process.wait(timeout=12)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait()


if __name__ == '__main__':
    sys.exit(main())
