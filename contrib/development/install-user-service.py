#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 dot-1245
# SPDX-License-Identifier: AGPL-3.0-or-later

"""Install a foreground dfmpd user unit after checking an existing private config.

No overwrite, autostart, environment import or secret-store changes by default.
--enable explicitly opts into systemctl --user enable --now. No root/linger.
"""
import argparse
import os
from pathlib import Path
import subprocess
import sys


def quote(value):
    if any(char in str(value) for char in ('\n', '\r', '\0')):
        raise ValueError('invalid unit path')
    # systemd specifiers are distinct from shell escaping; no shell is invoked.
    return '"' + str(value).replace('\\', '\\\\').replace('"', '\\"').replace('%', '%%').replace('$', '$$') + '"'


def unit(binary, boot):
    return '[Unit]\nDescription=DFMPD music daemon\nStartLimitIntervalSec=60\nStartLimitBurst=3\n\n[Service]\nType=simple\nExecStart=' + quote(binary) + ' -boot ' + quote(boot) + '\nRestart=on-failure\nRestartSec=3\nTimeoutStopSec=20\nKillMode=control-group\nUMask=0077\nNoNewPrivileges=true\n\n[Install]\nWantedBy=default.target\n'


def main():
    parser = argparse.ArgumentParser()
    config_home = Path(os.environ.get('XDG_CONFIG_HOME') or Path.home() / '.config')
    parser.add_argument('--boot', type=Path, default=config_home / 'dfmpd/boot.toml')
    parser.add_argument('--bin-dir', type=Path, default=Path.home() / '.local/bin')
    parser.add_argument('--unit-dir', type=Path, default=config_home / 'systemd/user')
    parser.add_argument('--enable', action='store_true', help='explicitly enable and start the unit after installation')
    args = parser.parse_args()
    try:
        if not config_home.is_absolute():
            raise ValueError('XDG_CONFIG_HOME must be absolute')
        boot = args.boot.resolve(strict=True)
        binary = (args.bin_dir / 'dfmpd').resolve(strict=True)
        target = args.unit_dir.absolute() / 'dfmpd.service'
        if args.enable and target.parent != (config_home / 'systemd/user').absolute():
            raise ValueError('--enable requires the normal user-unit directory')
        content = unit(binary, boot)
        if target.exists() or target.is_symlink():
            if target.is_symlink() or target.read_text() != content:
                raise ValueError('existing unit differs; review it manually')
        subprocess.run([str(binary), '-check', '-boot', str(boot)], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=15)
        target.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        if not target.exists():
            with open(target, 'x', opener=lambda path, flags: os.open(path, flags, 0o644)) as output:
                output.write(content)
        subprocess.run(['systemctl', '--user', 'daemon-reload'], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=15)
        if args.enable:
            subprocess.run(['systemctl', '--user', 'enable', '--now', 'dfmpd.service'], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=30)
        print('User unit installed; autostart ' + ('explicitly enabled.' if args.enable else 'unchanged.'))
        print('Inspect with systemctl --user status dfmpd.service and dfmpc doctor.')
        return 0
    except Exception as error:
        print('User service setup failed (' + type(error).__name__ + '); inspect config/unit and manager state. No rollback or secret diagnostics.', file=sys.stderr)
        return 1


if __name__ == '__main__':
    raise SystemExit(main())
