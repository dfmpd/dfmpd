#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 dot-1245
# SPDX-License-Identifier: AGPL-3.0-or-later

"""Opt-in public YouTube page -> real extractor -> relay -> mpv null decoding.

Supply a test video without music. No credentials, external music, audio output,
normal daemon settings or MPRIS registration are used. URLs are not printed.
"""
import argparse
import json
import os
from pathlib import Path
import shutil
import signal
import subprocess
import tempfile
import time

ROOT = Path(__file__).resolve().parents[3]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--url', required=True, help='explicit music-free public YouTube test video')
    parser.add_argument('--race', action='store_true')
    args = parser.parse_args()
    daemon = None
    stage = 'build'
    try:
        with tempfile.TemporaryDirectory(prefix='dfmpd-youtube-') as temporary:
            root = Path(temporary)
            binary = root / 'bin'
            binary.mkdir()
            env = dict(os.environ, GOWORK='off')
            if args.race:
                env['GORACE'] = 'halt_on_error=1 atexit_sleep_ms=0'
            for repo, commands in [('Core', ['dfmpd', 'dfmpc', 'dfmpd-configlang-toml']), ('MPV', ['dfmpd-playback-mpv']), ('YTDLP', ['dfmpd-source-ytdlp'])]:
                for command in commands:
                    subprocess.run(['go', 'build'] + (['-race'] if args.race else []) + ['-o', str(binary / command), './cmd/' + command], cwd=ROOT / repo, env=env, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            runtime = root / 'runtime'
            runtime.mkdir(mode=0o700)
            env['XDG_RUNTIME_DIR'] = str(runtime)

            def write(name, contents):
                path = root / name
                path.write_text(contents)
                path.chmod(0o600)
                return path

            engine = write('mpv-wrapper', '#!/bin/sh\nexec ' + json.dumps(shutil.which('mpv')) + ' --vo=null --ao=null "$@"\n')
            engine.chmod(0o700)
            registry = '[implementations.mpv]\nkind="playback"\nexecutable=' + json.dumps(str(binary / 'dfmpd-playback-mpv')) + '\nexpected_name="dfmpd-playback-mpv"\n[instances.output]\nimplementation="mpv"\nargs=' + json.dumps(['-video', '-mpv', str(engine)]) + '\n'
            registry += '[implementations.video]\nkind="connector"\nexecutable=' + json.dumps(str(binary / 'dfmpd-source-ytdlp')) + '\nexpected_name="dfmpd-source-ytdlp"\n[implementations.video.categories]\nsource=1\nmetadata=1\n[instances.videos]\nimplementation="video"\n'
            write('plugins.toml', registry)
            write('dfmpd.toml', 'connectors=["videos"]\n[playback]\ninstance="output"\n')
            boot = write('boot.toml', 'version=1\n[configlang]\nexecutable=' + json.dumps(str(binary / 'dfmpd-configlang-toml')) + '\n[files]\nplugins="plugins.toml"\ndaemon="dfmpd.toml"\n')
            daemon = subprocess.Popen([str(binary / 'dfmpd'), '-boot', str(boot)], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

            def cli(*command):
                result = subprocess.run([str(binary / 'dfmpc'), '--json', *command], env=env, capture_output=True, timeout=25)
                if result.returncode:
                    raise RuntimeError('IPC action failed')
                return json.loads(result.stdout) if result.stdout else None

            def state_is(predicate):
                deadline = time.monotonic() + 20
                while time.monotonic() < deadline:
                    if daemon.poll() is not None:
                        raise RuntimeError('daemon exited')
                    if (runtime / 'dfmpd/control.sock').exists():
                        state = cli('state')
                        if predicate(state):
                            return state
                    time.sleep(.05)
                raise RuntimeError('observation deadline')

            state_is(lambda _: True)
            stage = 'YouTube import and late resolution'
            cli('play-url', 'videos', args.url)
            initial = state_is(lambda s: s['state'] == 'playing' and s.get('position_seconds', 0) > 0)
            if initial.get('duration_seconds', 0) <= 0:
                raise RuntimeError('unknown media duration')
            stage = 'real decoded video observation'
            import socket
            endpoint = next(runtime.glob('dfmpd-*/ipc'))
            with socket.socket(socket.AF_UNIX) as peer:
                peer.settimeout(5)
                peer.connect(str(endpoint))
                peer.sendall(b'{"command":["get_property","video-params"],"request_id":1}\n')
                for line in peer.makefile('rb'):
                    reply = json.loads(line)
                    if reply.get('request_id') == 1:
                        if reply.get('error') != 'success' or reply.get('data', {}).get('w', 0) <= 0:
                            raise RuntimeError('video not decoded')
                        break
            stage = 'transport and queue'
            cli('pause')
            state_is(lambda s: s['state'] == 'paused')
            cli('seek', '2')
            cli('volume', '0')
            cli('resume')
            state_is(lambda s: s['state'] == 'playing')
            cli('import-url', 'videos', args.url)
            cli('next')
            state_is(lambda s: s['state'] == 'playing' and s['generation'] != initial['generation'])
            if cli('queue', 'list')['total'] != 2:
                raise RuntimeError('queue identity missing')
            cli('stop')
            state_is(lambda s: s['state'] == 'idle' and not s['session_active'])
            cli('resume')
            if cli('state')['state'] != 'idle':
                raise RuntimeError('Resume undid Stop')
            stage = 'cleanup'
            daemon.send_signal(signal.SIGTERM)
            if daemon.wait(timeout=15) != 0 or (runtime / 'dfmpd/control.sock').exists():
                raise RuntimeError('cleanup failed')
            print('PASS: real YouTube extractor -> private relay -> decoded mpv video; transport/Queue/cleanup (null audio/video)')
            return 0
    except Exception:
        print('YouTube E2E failed during ' + stage + '; private diagnostics suppressed')
        return 1
    finally:
        if daemon is not None and daemon.poll() is None:
            daemon.terminate()
            try:
                daemon.wait(timeout=15)
            except subprocess.TimeoutExpired:
                daemon.kill()
                daemon.wait(timeout=5)


if __name__ == '__main__':
    raise SystemExit(main())
