#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 dot-1245
# SPDX-License-Identifier: AGPL-3.0-or-later

"""Opt-in real Navidrome setup E2E, using private config/runtime and random keyring refs.

Reads the authorized Foundation .env without printing it. Creates temporary native
Secret Service items, removes only those items, and never edits production config.
Requires Linux, secret-tool, systemd-ask-password, mpv and an unlocked session keyring.
Audio uses null output. No daemon management or personal-account registration.
"""
import errno
import fcntl
import json
import os
from pathlib import Path
import pty
import runpy
import secrets
import select
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import termios
import time

ROOT = Path(__file__).resolve().parents[3]


def write(path, text):
    with open(path, 'x', opener=lambda p, flags: os.open(p, flags, 0o600)) as stream:
        stream.write(text)


def rpc(path, method, params=None):
    with socket.socket(socket.AF_UNIX) as client:
        client.settimeout(70)
        client.connect(str(path))
        client.sendall(json.dumps({'jsonrpc': '2.0', 'id': 'setup-e2e', 'method': method, 'params': params or {}}).encode() + b'\n')
        with client.makefile('rb') as stream:
            line = stream.readline(65537)
        response = json.loads(line)
        if response.get('id') != 'setup-e2e' or 'error' in response:
            raise RuntimeError('IPC operation failed')
        return response['result']


def wizard(command, env, instance, settings):
    master, slave = pty.openpty()
    def terminal():
        os.setsid()
        fcntl.ioctl(slave, termios.TIOCSCTTY, 0)
    process = subprocess.Popen(command, stdin=slave, stdout=slave, stderr=slave, env=env, preexec_fn=terminal)
    os.close(slave)
    captured = bytearray()
    cursor = 0
    def receive(timeout):
        if select.select([master], [], [], timeout)[0]:
            try:
                data = os.read(master, 8192)
            except OSError as error:
                if error.errno == errno.EIO:
                    return False
                raise
            if not data:
                return False
            captured.extend(data)
            if len(captured) > 65536:
                raise RuntimeError('wizard output exceeded bound')
        return True
    def answer(marker, value):
        nonlocal cursor
        deadline = time.monotonic() + 40
        while True:
            index = captured.find(marker.encode(), cursor)
            if index >= 0:
                cursor = index + len(marker)
                os.write(master, value.encode() + b'\n')
                return
            if time.monotonic() > deadline or not receive(.2):
                raise RuntimeError('wizard did not reach expected input')
    try:
        answer('Implementation:', 'library')
        answer('New instance ID [home]:', instance)
        answer('Authentication form [password]:', 'api-key' if 'api_key' in settings else 'password')
        answer('Server URL:', settings['server'])
        if 'username' in settings:
            answer('Username:', settings['username'])
        answer('Use as default Source? (y/n) [y]:', 'y')
        answer('Provider IDs (comma separated; empty skips):', 'file-info')
        field = 'api_key' if 'api_key' in settings else 'password'
        answer('API key:' if field == 'api_key' else 'Password:', settings[field])
        answer('Continue? (y/n) [n]:', 'y')
        deadline = time.monotonic() + 70
        while process.poll() is None:
            receive(.2)
            if time.monotonic() > deadline:
                raise RuntimeError('wizard completion timed out')
        while receive(.1):
            pass
        if process.returncode or b'Applied: yes' not in captured or b'Saved: yes' not in captured or settings[field].encode() in captured:
            raise RuntimeError('wizard failed or disclosed secret')
    finally:
        if process.poll() is None:
            process.kill()
            process.wait(timeout=5)
        os.close(master)


def main():
    stage = 'initialize'
    try:
        helpers = runpy.run_path(str(ROOT / 'Core/contrib/development/navidrome-e2e.py'))
        settings = helpers['credentials']()
        with tempfile.TemporaryDirectory(prefix='dfmpd-setup-') as temporary:
            directory = Path(temporary)
            directory.chmod(0o700)
            binary = directory / 'bin'
            binary.mkdir(mode=0o700)
            env = dict(os.environ, GOWORK='off')
            stage = 'build'
            for repo, commands in [('Core', ['dfmpd', 'dfmpc', 'dfmpd-configlang-toml']), ('Navidrome', ['dfmpd-navidrome']), ('MPV', ['dfmpd-playback-mpv']), ('FileMetadata', ['dfmpd-metadata-file'])]:
                for command in commands:
                    subprocess.run(['go', 'build', '-o', str(binary / command), './cmd/' + command], cwd=ROOT / repo, env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True)
            runtime = directory / 'runtime'
            runtime.mkdir(mode=0o700)
            env['XDG_RUNTIME_DIR'] = str(runtime)
            wrapper = directory / 'mpv-null'
            write(wrapper, '#!/bin/sh\nexec ' + json.dumps(shutil.which('mpv')) + ' --ao=null "$@"\n')
            wrapper.chmod(0o700)
            write(directory / 'plugins.toml', '\n'.join([
                '[implementations.mpv]', 'kind="playback"', 'executable=' + json.dumps(str(binary / 'dfmpd-playback-mpv')), 'expected_name="dfmpd-playback-mpv"',
                '[instances.output]', 'implementation="mpv"', 'args=["-mpv",' + json.dumps(str(wrapper)) + ']',
                '[implementations.library]', 'kind="connector"', 'executable=' + json.dumps(str(binary / 'dfmpd-navidrome')), 'expected_name="dfmpd-navidrome"',
                '[implementations.library.categories]', 'source=1', 'metadata=1',
                '[implementations.fileinfo]', 'kind="connector"', 'executable=' + json.dumps(str(binary / 'dfmpd-metadata-file')), 'expected_name="dfmpd-metadata-file"',
                '[implementations.fileinfo.categories]', 'metadata=1', '[instances.file-info]', 'implementation="fileinfo"', '',
            ]))
            write(directory / 'dfmpd.toml', '[playback]\ninstance="output"\n')
            boot = directory / 'boot.toml'
            write(boot, 'version=1\n[configlang]\nexecutable=' + json.dumps(str(binary / 'dfmpd-configlang-toml')) + '\n[files]\nplugins="plugins.toml"\ndaemon="dfmpd.toml"\n')
            log = directory / 'daemon.log'
            scope = 'setup-e2e-' + secrets.token_hex(6)
            daemon = None
            try:
                stage = 'daemon-start'
                with log.open('wb') as diagnostics:
                    daemon = subprocess.Popen([str(binary / 'dfmpd'), '-boot', str(boot)], env=env, stderr=diagnostics, stdout=subprocess.DEVNULL)
                path = runtime / 'dfmpd/control.sock'
                deadline = time.monotonic() + 10
                while not path.exists():
                    if daemon.poll() is not None or time.monotonic() > deadline:
                        raise RuntimeError('daemon startup failed')
                    time.sleep(.05)
                cli = [str(binary / 'dfmpc'), '--socket', str(path)]
                stage = 'inline-keyring-setup'
                field = 'api_key' if 'api_key' in settings else 'password'
                command = cli + ['--json', 'setup', 'add', 'library', '--id', scope + '-inline', '--set', 'server=' + settings['server'], '--secret-stdin', field, '--default', '--metadata-provider', 'file-info']
                if field == 'api_key':
                    command += ['--form', 'api-key']
                else:
                    command += ['--set', 'username=' + settings['username']]
                result = subprocess.run(command, input=settings[field] + '\n', text=True, env=env, capture_output=True, timeout=70)
                if result.returncode or not json.loads(result.stdout).get('applied') or settings[field] in result.stdout + result.stderr:
                    raise RuntimeError('inline setup failed')
                stage = 'wizard-keyring-setup'
                wizard(cli + ['--lang', 'en', 'setup'], env, scope + '-wizard', settings)
                stage = 'search-playback-after-live-reload'
                # Both independently configured namespaces stay active.
                instances = rpc(path, 'setup.status')['instances']
                if scope + '-inline' not in instances or scope + '-wizard' not in instances:
                    raise RuntimeError('multi-account state missing')
                account = scope + '-wizard'
                album = None
                offset = 0
                for _ in range(40):
                    page = rpc(path, 'source.children', {'instance_id': account, 'collection': 'albums', 'offset': offset, 'limit': 50})
                    album = next((v for v in page['items'] if 'free stuff' in v['metadata'].get('title', '').casefold()), None)
                    if album is not None or page.get('next_offset') is None:
                        break
                    offset = page['next_offset']
                if album is None:
                    raise RuntimeError('Free Stuff EP test album unavailable')
                found = rpc(path, 'source.children', {'instance_id': account, 'parent': album['reference'], 'offset': 0, 'limit': 50})
                tracks = found['items']
                if not tracks:
                    raise RuntimeError('test tracks unavailable')
                searched = rpc(path, 'source.search', {'instance_id': account, 'query': tracks[0]['metadata']['title'], 'offset': 0, 'limit': 50})
                if not any(v['reference'] == tracks[0]['reference'] for v in searched['items']):
                    raise RuntimeError('track search failed')
                ref = tracks[0]['reference']
                rpc(path, 'queue.add', {'identity': {'source_id': ref['instance_id'], 'item_id': ref['id']}})
                queue = rpc(path, 'queue.list', {'offset': 0, 'limit': 10})
                rpc(path, 'queue.play', {'entry_id': queue['entries'][0]['entry_id']})
                deadline = time.monotonic() + 12
                while True:
                    state = rpc(path, 'player.state')
                    if state.get('state') == 'playing':
                        break
                    if time.monotonic() > deadline:
                        raise RuntimeError('playback did not start')
                    time.sleep(.1)
                rpc(path, 'playback.stop')
                stage = 'secret-nondisclosure'
                for config_file in [*directory.glob('*.toml'), *directory.glob('.managed/*/*'), log]:
                    if config_file.is_file() and settings[field].encode() in config_file.read_bytes():
                        raise RuntimeError('secret disclosed in files')
                print('PASS: inline + real hidden-prompt wizard; native keyring; two instances; live reload; search/queue/mpv null playback; secret non-disclosure')
            finally:
                cleanup_failed = False
                try:
                    for manifest in directory.glob('.managed/*/credential-refs.json'):
                        for ref in json.loads(manifest.read_text()):
                            if not ref['instance_id'].startswith(scope):
                                cleanup_failed = True
                                continue
                            try:
                                completed = subprocess.run(['secret-tool', 'clear', 'application', 'dfmpd', 'instance', ref['instance_id'], 'credential_ref', ref['ref']], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=8)
                                if completed.returncode:
                                    cleanup_failed = True
                            except (OSError, subprocess.SubprocessError):
                                cleanup_failed = True
                finally:
                    if daemon is not None:
                        if daemon.poll() is None:
                            daemon.send_signal(signal.SIGTERM)
                        daemon.wait(timeout=20)
                if cleanup_failed:
                    raise RuntimeError('temporary credential cleanup failed')
    except Exception:
        print('FAIL: setup E2E at ' + stage + '; diagnostics suppressed to protect credentials', file=sys.stderr)
        return 1
    return 0


if __name__ == '__main__':
    sys.exit(main())
