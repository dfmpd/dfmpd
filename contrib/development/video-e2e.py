#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 dot-1245
# SPDX-License-Identifier: AGPL-3.0-or-later

"""Own generated silent video -> real yt-dlp -> Core -> mpv/mpvpaper.

Default is null video/audio; --paper-output explicitly opens a wallpaper surface
on the named Wayland output for this test. Existing services/config are untouched.
No external media or credentials are used.
"""
import argparse
import importlib.util
import http.server
import json
import os
import re
from pathlib import Path
import shutil
import shlex
import signal
import socket
import subprocess
import tempfile
import threading
import time
import uuid

ROOT = Path(__file__).resolve().parents[3]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--race', action='store_true')
    parser.add_argument('--paper-output')
    parser.add_argument('--user-service', action='store_true', help='use an isolated transient systemd user service and test crash/restart')
    parser.add_argument('--persistent-queue', action='store_true')
    parser.add_argument('--file-metadata', action='store_true')
    parser.add_argument('--with-navidrome', action='store_true', help='also test the authorized .env account in a mixed-source queue')
    parser.add_argument('--stress-cycles', type=int, default=0)
    args = parser.parse_args()
    if args.stress_cycles < 0 or args.stress_cycles > 100:
        parser.error('--stress-cycles must be between 0 and 100')
    daemon = None
    server = None
    stage = 'build'
    try:
        with tempfile.TemporaryDirectory(prefix='dfmpd-video-') as directory:
            root = Path(directory)
            binary = root / 'bin'
            binary.mkdir()
            env = dict(os.environ, GOWORK='off')
            if args.paper_output:
                display = env.get('WAYLAND_DISPLAY', '')
                if display and not os.path.isabs(display):
                    env['WAYLAND_DISPLAY'] = str(Path(env['XDG_RUNTIME_DIR']) / display)
            if args.race:
                env['GORACE'] = 'halt_on_error=1 atexit_sleep_ms=0'
            for repo, commands in [('Core', ['dfmpd', 'dfmpc', 'dfmpd-configlang-toml']), ('MPV', ['dfmpd-playback-mpv']), ('YTDLP', ['dfmpd-source-ytdlp'])]:
                for command in commands:
                    subprocess.run(['go', 'build'] + (['-race'] if args.race else []) + ['-o', str(binary / command), './cmd/' + command], cwd=ROOT / repo, env=env, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            if args.file_metadata:
                subprocess.run(['go', 'build'] + (['-race'] if args.race else []) + ['-o', str(binary / 'dfmpd-metadata-file'), './cmd/dfmpd-metadata-file'], cwd=ROOT / 'FileMetadata', env=env, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            if args.with_navidrome:
                subprocess.run(['go', 'build'] + (['-race'] if args.race else []) + ['-o', str(binary / 'dfmpd-navidrome'), './cmd/dfmpd-navidrome'], cwd=ROOT / 'Navidrome', env=env, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            stage = 'generate own silent video'
            clip = root / 'clip.mp4'
            subprocess.run(['ffmpeg', '-hide_banner', '-loglevel', 'error', '-f', 'lavfi', '-i', 'testsrc2=size=160x90:rate=15', '-f', 'lavfi', '-i', 'anullsrc=r=48000:cl=stereo', '-t', '8', '-c:v', 'libx264', '-pix_fmt', 'yuv420p', '-c:a', 'aac', '-movflags', '+faststart', str(clip)], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            video = clip.read_bytes()

            class Handler(http.server.BaseHTTPRequestHandler):
                def log_message(self, *_):
                    pass

                def do_HEAD(self):
                    self.serve(False)

                def do_GET(self):
                    self.serve(True)

                def serve(self, body):
                    if self.path == '/page.html':
                        content = b'<html><head><title>DFMPD generated fixture</title></head><body><video controls src="/clip.mp4"></video></body></html>'
                        self.send_response(200)
                        self.send_header('Content-Type', 'text/html')
                        self.send_header('Content-Length', str(len(content)))
                        self.end_headers()
                        if body:
                            self.wfile.write(content)
                        return
                    if self.path != '/clip.mp4':
                        self.send_error(404)
                        return
                    start, end = 0, len(video) - 1
                    partial = self.headers.get('Range')
                    if partial:
                        value = partial.removeprefix('bytes=')
                        low, high = value.split('-', 1)
                        start = int(low or '0')
                        end = min(int(high) if high else end, end)
                        if start > end:
                            self.send_error(416)
                            return
                    self.send_response(206 if partial else 200)
                    self.send_header('Content-Type', 'video/mp4')
                    self.send_header('Content-Length', str(end - start + 1))
                    self.send_header('Accept-Ranges', 'bytes')
                    if partial:
                        self.send_header('Content-Range', f'bytes {start}-{end}/{len(video)}')
                    self.end_headers()
                    if body:
                        try:
                            self.wfile.write(video[start:end + 1])
                        except (BrokenPipeError, ConnectionResetError):
                            pass

            server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Handler)
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            uri = 'http://127.0.0.1:' + str(server.server_port) + '/page.html'
            runtime = root / 'runtime'
            runtime.mkdir(mode=0o700)
            env['XDG_RUNTIME_DIR'] = str(runtime)

            def write(name, content):
                path = root / name
                path.write_text(content)
                path.chmod(0o600)
                return path

            if args.paper_output:
                paper_executable = shutil.which('mpvpaper')
                if not paper_executable:
                    raise RuntimeError('mpvpaper missing')
                paper_log = write('paper.log', '')
                wrapper = write('paper-wrapper', '#!/bin/sh\noptions="$2 ao=null"\nshift 2\nexec ' + shlex.quote(paper_executable) + ' -o "$options" "$@" >' + shlex.quote(str(paper_log)) + ' 2>&1\n')
                wrapper.chmod(0o700)
                playback_args = ['-backend', 'mpvpaper', '-mpvpaper', str(wrapper), '-output', args.paper_output]
            else:
                wrapper = write('mpv-wrapper', '#!/bin/sh\nexec ' + json.dumps(shutil.which('mpv')) + ' --vo=null --ao=null "$@"\n')
                wrapper.chmod(0o700)
                playback_args = ['-video', '-mpv', str(wrapper)]
            registration = '[implementations.mpv]\nkind="playback"\nexecutable=' + json.dumps(str(binary / 'dfmpd-playback-mpv')) + '\nexpected_name="dfmpd-playback-mpv"\n[instances.output]\nimplementation="mpv"\nargs=' + json.dumps(playback_args) + '\n'
            registration += '[implementations.video]\nkind="connector"\nexecutable=' + json.dumps(str(binary / 'dfmpd-source-ytdlp')) + '\nexpected_name="dfmpd-source-ytdlp"\n[implementations.video.categories]\nsource=1\nmetadata=1\n[instances.videos]\nimplementation="video"\nconfig="video.toml"\n'
            connectors = ['videos']
            if args.with_navidrome:
                spec = importlib.util.spec_from_file_location('dfmpd_setup', Path(__file__).with_name('configure.py'))
                setup = importlib.util.module_from_spec(spec)
                spec.loader.exec_module(setup)
                account = setup.settings(ROOT / '.env')
                write('account.toml', ''.join(key + '=' + json.dumps(value) + '\n' for key, value in account.items()))
                registration += '[implementations.library]\nkind="connector"\nexecutable=' + json.dumps(str(binary / 'dfmpd-navidrome')) + '\nexpected_name="dfmpd-navidrome"\n[implementations.library.categories]\nsource=1\nmetadata=1\nartwork=1\nlyrics=1\n[instances.home]\nimplementation="library"\nconfig="account.toml"\n'
                connectors.append('home')
            if args.file_metadata:
                registration += '[implementations.fileinfo]\nkind="connector"\nexecutable=' + json.dumps(str(binary / 'dfmpd-metadata-file')) + '\nexpected_name="dfmpd-metadata-file"\n[implementations.fileinfo.categories]\nmetadata=1\n[instances.file-info]\nimplementation="fileinfo"\n'
                connectors.append('file-info')
            write('plugins.toml', registration)
            write('video.toml', 'executable=' + json.dumps(shutil.which('yt-dlp')) + '\nallowed_hosts=["127.0.0.1"]\n')
            state_config = '\n[queue]\npersist=true\nstate_file=' + json.dumps(str(root / 'state/queue.json')) + '\n' if args.persistent_queue else ''
            metadata_config = 'metadata_providers=["file-info"]\n' if args.file_metadata else ''
            write('dfmpd.toml', metadata_config + 'connectors=' + json.dumps(connectors) + '\n[playback]\ninstance="output"\n' + state_config)
            boot = write('boot.toml', 'version=1\n[configlang]\nexecutable=' + json.dumps(str(binary / 'dfmpd-configlang-toml')) + '\n[files]\nplugins="plugins.toml"\ndaemon="dfmpd.toml"\n')
            stage = 'daemon startup'
            if args.user_service:
                class Service:
                    def __init__(self):
                        self.name = 'dfmpd-acceptance-' + uuid.uuid4().hex
                        self.stopped = False
                        command = ['systemd-run', '--user', '--collect', '--quiet', '--unit=' + self.name,
                                   '--property=Restart=on-failure', '--property=RestartSec=1',
                                   '--property=KillMode=control-group', '--property=TimeoutStopSec=20',
                                   '--property=UMask=0077', '--property=NoNewPrivileges=yes',
                                   '--setenv=XDG_RUNTIME_DIR=' + str(runtime)]
                        if args.paper_output:
                            command += ['--setenv=WAYLAND_DISPLAY=' + env.get('WAYLAND_DISPLAY', '')]
                        subprocess.run(command + [str(binary / 'dfmpd'), '-boot', str(boot)], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=15)

                    def poll(self):
                        if self.stopped:
                            return 0
                        r = subprocess.run(['systemctl', '--user', 'show', self.name, '--property=ActiveState', '--value'], capture_output=True, timeout=5)
                        state = r.stdout.strip()
                        if state in (b'active', b'activating', b'reloading', b'deactivating'):
                            return None
                        return 1

                    @property
                    def pid(self):
                        r = subprocess.run(['systemctl', '--user', 'show', self.name, '--property=MainPID', '--value'], check=True, capture_output=True, timeout=5)
                        return int(r.stdout.strip())

                    def send_signal(self, sig):
                        if sig == signal.SIGKILL:
                            subprocess.run(['systemctl', '--user', 'kill', '--kill-whom=main', '--signal=KILL', self.name], check=True, capture_output=True, timeout=5)
                        else:
                            subprocess.run(['systemctl', '--user', 'stop', self.name], check=True, capture_output=True, timeout=25)
                            self.stopped = True

                    def wait(self, timeout):
                        deadline = time.monotonic() + timeout
                        while time.monotonic() < deadline:
                            code = self.poll()
                            if code is not None:
                                return code
                            time.sleep(.1)
                        raise subprocess.TimeoutExpired(self.name, timeout)

                    def terminate(self):
                        self.send_signal(signal.SIGTERM)

                    def kill(self):
                        subprocess.run(['systemctl', '--user', 'stop', '--no-block', self.name], capture_output=True, timeout=5)
                        subprocess.run(['systemctl', '--user', 'kill', '--signal=KILL', self.name], capture_output=True, timeout=5)
                        self.stopped = True

                daemon = Service()
            else:
                daemon = subprocess.Popen([str(binary / 'dfmpd'), '-boot', str(boot)], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            control = runtime / 'dfmpd/control.sock'

            def cli(*command):
                result = subprocess.run([str(binary / 'dfmpc'), '--json', *command], env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=35)
                if result.returncode:
                    if args.paper_output and not args.with_navidrome:
                        print('fixture command:', command[0])
                        for line in result.stderr.decode(errors='replace').splitlines():
                            if 'http' not in line.lower():
                                print('fixture client:', line)
                        # Only this generated local fixture is logged; never
                        # echo a stream URL or an arbitrary plugin response.
                        for line in paper_log.read_text(errors='replace').splitlines()[-12:]:
                            if 'http' not in line.lower():
                                print('paper fixture:', re.sub(r'\x1b\[[0-9;]*m', '', line))
                    raise RuntimeError('CLI failed')
                return json.loads(result.stdout)

            def await_state(predicate):
                deadline = time.monotonic() + 15
                state = {}
                while time.monotonic() < deadline:
                    if daemon.poll() is not None:
                        raise RuntimeError('daemon exited')
                    if control.exists():
                        state = cli('state')
                        if predicate(state):
                            return state
                    time.sleep(.1)
                if args.paper_output and not args.with_navidrome:
                    print('fixture state:', state.get('state'), state.get('stop_reason'), state.get('outcome'))
                    for line in paper_log.read_text(errors='replace').splitlines()[-16:]:
                        if 'http' not in line.lower():
                            print('paper fixture:', re.sub(r'\x1b\[[0-9;]*m', '', line))
                raise RuntimeError('state deadline')

            await_state(lambda _: True)
            stage = 'real extractor import and playback'
            cli('volume', '0')
            cli('play', uri)  # select the sole importer, even if discovery defaults to Navidrome
            playing = await_state(lambda s: s['state'] == 'playing')
            stage = 'video stream observation'
            ipc = next(runtime.glob('dfmpd-*/ipc'))
            with socket.socket(socket.AF_UNIX) as peer:
                peer.settimeout(5)
                peer.connect(str(ipc))
                peer.sendall(b'{"command":["get_property","video-params"],"request_id":1}\n')
                for line in peer.makefile('rb'):
                    reply = json.loads(line)
                    if reply.get('request_id') == 1:
                        if reply.get('error') != 'success' or reply.get('data', {}).get('w') != 160:
                            raise RuntimeError('video stream not decoded')
                        break
            if not args.paper_output:
                stage = 'video-window close preserves reusable engine'
                with socket.socket(socket.AF_UNIX) as peer:
                    peer.settimeout(5)
                    peer.connect(str(ipc))
                    peer.sendall(b'{"command":["keypress","CLOSE_WIN"],"request_id":2}\n')
                    for line in peer.makefile('rb'):
                        reply = json.loads(line)
                        if reply.get('request_id') == 2:
                            if reply.get('error') != 'success':
                                raise RuntimeError('window-close input failed')
                            break
                await_state(lambda s: s['state'] == 'idle' and not s['session_active'])
                cli('play')
                playing = await_state(lambda s: s['state'] == 'playing')
            stage = 'pause resume seek queue and stop'
            cli('pause')
            await_state(lambda s: s['state'] == 'paused')
            cli('seek', '2')
            cli('resume')
            await_state(lambda s: s['state'] == 'playing')
            cli('import-url', 'videos', uri)
            cli('next')
            changed = await_state(lambda s: s['state'] == 'playing' and s['generation'] != playing['generation'])
            if cli('queue', 'list')['total'] != 2:
                raise RuntimeError('duplicate imports lost')
            if args.with_navidrome:
                stage = 'mixed Navidrome and extracted-video queue'
                cli('pause')
                songs = cli('search', 'home', '', '--limit', '1')['items']
                if not songs:
                    raise RuntimeError('live fixture library is empty')
                cli('queue', 'add', 'home', songs[0]['reference']['id'])
                cli('next')
                await_state(lambda s: s['state'] == 'paused' and s.get('current', {}).get('identity', {}).get('source_id') == 'home')
                cli('resume')
                await_state(lambda s: s['state'] == 'playing' and s.get('current', {}).get('identity', {}).get('source_id') == 'home' and (s.get('position_seconds') or 0) > 0)
                cli('pause')
                cli('previous')
                await_state(lambda s: s['state'] == 'paused' and s.get('current', {}).get('identity', {}).get('source_id') == 'videos')
                cli('resume')
                await_state(lambda s: s['state'] == 'playing')
                print('PASS: mixed Navidrome/video queue, paused cross-source Next/Previous and default URI routing')
            if args.stress_cycles:
                stage = 'bounded repeated queue/transport stress'
                cli('pause')
                baseline_pid = daemon.pid
                baseline_fds = len(list(Path('/proc', str(baseline_pid), 'fd').iterdir()))
                initial_total = cli('queue', 'list')['total']
                cli('repeat', 'queue')
                for cycle in range(args.stress_cycles):
                    before = cli('state')['current']['entry_id']
                    cli('next')
                    await_state(lambda s: s['state'] == 'paused')
                    cli('volume', str(cycle % 20))
                    cli('seek', '1')
                    cli('previous')
                    returned = await_state(lambda s: s['state'] == 'paused')
                    if returned['current']['entry_id'] != before:
                        raise RuntimeError('history drift during stress')
                    cli('resume')
                    await_state(lambda s: s['state'] == 'playing')
                    cli('pause')
                if cli('queue', 'list')['total'] != initial_total or daemon.pid != baseline_pid:
                    raise RuntimeError('queue or daemon changed during stress')
                final_fds = len(list(Path('/proc', str(baseline_pid), 'fd').iterdir()))
                if final_fds > baseline_fds + 8:
                    raise RuntimeError('file descriptor growth during stress')
                cli('repeat', 'off')
                print('PASS: transport stress cycles=' + str(args.stress_cycles) + '; daemon FD count=' + str(baseline_fds) + '->' + str(final_fds))
            cli('stop')
            await_state(lambda s: s['state'] == 'idle' and not s['session_active'])
            cli('resume')
            if cli('state')['session_active']:
                raise RuntimeError('Resume undid Stop')
            if args.user_service:
                stage = 'systemd crash restart and stale socket recovery'
                if args.persistent_queue:
                    await_state(lambda s: s.get('persistence') is not None and not s['persistence']['pending'] and not s['persistence'].get('error'))
                old_boot = cli('state')['boot_id']
                daemon.send_signal(signal.SIGKILL)
                deadline = time.monotonic() + 20
                while time.monotonic() < deadline:
                    try:
                        recovered = cli('state')
                    except (RuntimeError, subprocess.TimeoutExpired):
                        time.sleep(.1)
                        continue
                    if recovered['boot_id'] != old_boot:
                        if recovered['session_active']:
                            raise RuntimeError('restart silently resumed playback')
                        if args.persistent_queue and cli('queue', 'list')['total'] != (3 if args.with_navidrome else 2):
                            raise RuntimeError('saved queue lost after restart')
                        break
                    time.sleep(.1)
                else:
                    raise RuntimeError('service failed to recover stale socket')
                print('PASS: actual transient systemd user service crash/restart and owned-socket recovery' + ('; saved queue restored stopped' if args.persistent_queue else ''))
            stage = 'process shutdown'
            daemon.send_signal(signal.SIGTERM)
            if daemon.wait(timeout=15) != 0 or control.exists():
                raise RuntimeError('daemon cleanup failed')
            print('PASS: real yt-dlp -> Core relay -> ' + ('mpvpaper surface' if args.paper_output else 'mpv null video/audio') + '; decode/controls/queue/cleanup')
            return 0
    except Exception:
        print('Video E2E failed during ' + stage + ' (diagnostics suppressed)')
        return 1
    finally:
        if daemon is not None and daemon.poll() is None:
            daemon.terminate()
            try:
                daemon.wait(timeout=15)
            except subprocess.TimeoutExpired:
                daemon.kill()
                daemon.wait()
        if server is not None:
            server.shutdown()
            server.server_close()


if __name__ == '__main__':
    raise SystemExit(main())
