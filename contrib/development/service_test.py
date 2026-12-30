# SPDX-FileCopyrightText: 2026 dot-1245
# SPDX-License-Identifier: AGPL-3.0-or-later

import importlib.util
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('user_service', Path(__file__).with_name('install-user-service.py'))
service = importlib.util.module_from_spec(spec)
spec.loader.exec_module(service)


class ServiceTest(unittest.TestCase):
    def test_unit_paths_and_no_implicit_start(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            binary = root / 'bin % dollar$'
            binary.mkdir()
            (binary / 'dfmpd').write_text('fixture')
            boot = root / 'boot.toml'
            boot.write_text('fixture')
            target = root / 'units'
            commands = []
            with patch('sys.argv', ['install-user-service.py', '--boot', str(boot), '--bin-dir', str(binary), '--unit-dir', str(target)]), patch.object(service.subprocess, 'run', lambda command, **kwargs: commands.append(command)):
                self.assertEqual(service.main(), 0)
                self.assertFalse(any('enable' in cmd or 'start' in cmd for cmd in commands))
                self.assertIn('%%', (target / 'dfmpd.service').read_text())
                self.assertIn('$$', (target / 'dfmpd.service').read_text())
                (target / 'dfmpd.service').write_text('user changes')
                self.assertEqual(service.main(), 1)
                self.assertEqual((target / 'dfmpd.service').read_text(), 'user changes')
