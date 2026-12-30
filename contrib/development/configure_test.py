# SPDX-FileCopyrightText: 2026 dot-1245
# SPDX-License-Identifier: AGPL-3.0-or-later

"""Offline setup regression tests; never accesses a user's real keyring."""
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('configure', Path(__file__).with_name('configure.py'))
configure = importlib.util.module_from_spec(spec)
spec.loader.exec_module(configure)


class SetupTest(unittest.TestCase):
    def test_keyring_references_and_no_overwrite(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            env = root / '.env'
            env.write_text('NAVIDROME_URL=https://example.invalid\nNAVIDROME_USERNAME=test\nNAVIDROME_PASSWORD=fixture-private-value\n')
            env.chmod(0o600)
            config = root / 'config'
            args = ['configure.py', '--keyring', '--managed-mpris', '--with-ytdlp', '--video',
                    '--env', str(env), '--config-dir', str(config), '--bin-dir', str(root / 'bin')]
            calls = []

            def run(command, **kwargs):
                calls.append((command, kwargs))

            with patch('sys.argv', args), patch.object(configure.subprocess, 'run', run):
                self.assertEqual(configure.main(), 0)
                self.assertEqual(configure.main(), 1)
            self.assertEqual(len(calls), 1)
            self.assertEqual(calls[0][0][:2], ['secret-tool', 'store'])
            self.assertEqual(calls[0][1]['input'], 'fixture-private-value')
            for path in config.iterdir():
                self.assertNotIn('fixture-private-value', path.read_text())
                self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            self.assertIn('[instances.home.credentials]', (config / 'plugins.toml').read_text())
            self.assertNotIn('password', (config / 'home.toml').read_text())
            self.assertIn('persist=true', (config / 'dfmpd.toml').read_text())


if __name__ == '__main__':
    unittest.main()
