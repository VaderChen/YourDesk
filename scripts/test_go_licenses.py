import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

import android_release
import go_licenses
import release


@unittest.skipUnless(shutil.which('go'), '需要 Go')
class ModuleLicenses(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name).resolve()
        self.env = dict(os.environ, GOWORK='off', GOPROXY='off', GOFLAGS='')
        self.module('alpha', {'LICENSE': 'MIT Alpha\n', 'NOTICE.txt': 'Alpha notice\n', 'license_test.go': 'package alpha\n',
                              'nested/nested.go': 'package nested\n', 'nested/COPYING': 'BSD Nested\n',
                              'unused/unused.go': 'package unused\n', 'unused/LICENSE': 'Unused\n'})
        self.module('beta', {'LICENCE.md': 'MIT Alpha\r\n'})
        self.module('app/own', {})
        self.module('app/patched', {'LICENSE': 'MIT Patched\n'})
        self.module('unlicensed', {})
        app = self.root / 'app'
        names = {'alpha': '../alpha', 'beta': '../beta', 'own': './own', 'patched': './patched', 'unlicensed': '../unlicensed'}
        (app / 'go.mod').write_text('module example.com/app\n\ngo 1.21\n' + ''.join(
            f'\nrequire example.com/{name} v1.0.0\n\nreplace example.com/{name} => {path}\n' for name, path in names.items()))
        self.write(app / 'good/main.go', 'package main\n\nimport (\n\t_ "example.com/alpha"\n\t_ "example.com/alpha/nested"\n\t_ "example.com/beta"\n\t_ "example.com/own"\n\t_ "example.com/patched"\n)\n\nfunc main() {}\n')
        self.write(app / 'bad/main.go', 'package main\n\nimport _ "example.com/unlicensed"\n\nfunc main() {}\n')

    def write(self, path, text):
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(text.encode())

    def module(self, folder, files):
        name = folder.rsplit('/')[-1]
        self.write(self.root / folder / 'go.mod', f'module example.com/{name}\n\ngo 1.21\n')
        self.write(self.root / folder / f'{name}.go', f'package {name}\n')
        for path, text in files.items():
            self.write(self.root / folder / path, text)

    def test_lists_linked_modules_once_per_text(self):
        target = go_licenses.write(self.root / 'out/licenses.txt', ['./good'], self.root / 'app', self.env)
        text = target.read_text(encoding='utf-8')
        self.assertIn('example.com/alpha v1.0.0\nexample.com/beta v1.0.0\n' + '-' * 80 + '\nMIT Alpha\n', text)
        self.assertEqual(text.count('MIT Alpha'), 1)
        self.assertIn('Alpha notice', text)
        self.assertIn('example.com/alpha v1.0.0 (nested/COPYING)\n' + '-' * 80 + '\nBSD Nested\n', text)
        self.assertIn('Go standard library', text)
        # 放在專案目錄內的修改版仍須附上原授權。
        self.assertIn('example.com/patched v1.0.0 (modified)\n' + '-' * 80 + '\nMIT Patched\n', text)
        for absent in ('Unused', 'package alpha', 'example.com/own', 'example.com/unlicensed'):
            self.assertNotIn(absent, text)
        self.assertEqual([path.name for path in target.parent.iterdir()], [target.name])

    def test_missing_license_stops_packaging(self):
        target = self.root / 'out/licenses.txt'
        with self.assertRaisesRegex(ValueError, 'example.com/unlicensed'):
            go_licenses.write(target, ['./bad'], self.root / 'app', self.env)
        self.assertFalse(target.exists())


@unittest.skipUnless(shutil.which('go'), '需要 Go')
class ProjectLicenses(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.folder = Path(temporary.name)

    def generate(self, action):
        try:
            return action()
        except subprocess.CalledProcessError:
            self.skipTest('本機沒有完整的 Go 模組快取')

    def test_every_package_kind_has_license_texts(self):
        desktop = ['./cmd/client', './cmd/remote', './cmd/desktop']
        for target, packages, tags, expected in (
                ('darwin/arm64', desktop, release.DESKTOP_TAGS, ('hajimehoshi/ebiten', 'webview/webview_go', 'pion/webrtc')),
                ('windows/amd64', desktop, release.DESKTOP_TAGS, ('hajimehoshi/ebiten', 'webview/webview_go', 'pion/webrtc')),
                ('linux/arm64', ['./cmd/client'], [], ('pion/webrtc', 'coder/websocket')),
                ('windows/amd64', ['./cmd/winpe'], ['winpe'], ('pion/webrtc', 'coder/websocket'))):
            with self.subTest(target=target, packages=packages):
                self.generate(lambda: release.copy_module_licenses(self.folder, target, packages, tags))
                text = (self.folder / 'ThirdPartyLicenses' / go_licenses.FILE_NAME).read_text(encoding='utf-8')
                for name in expected:
                    self.assertRegex(text, rf'(?m)^github\.com/{name}\S* v')

    def test_interface_components_have_license_texts(self):
        release.copy_model_licenses(self.folder)
        names = {path.name for path in (self.folder / 'ThirdPartyLicenses').iterdir()}
        self.assertLessEqual({'xterm-LICENSE.txt', 'addon-fit-LICENSE.txt', 'FontAwesome-LICENSE.txt'}, names)

    def test_android_asset_matches_current_modules(self):
        generated = self.generate(lambda: android_release.write_module_licenses(self.folder))
        saved = android_release.ANDROID / 'app/src/main/assets' / android_release.MODULE_LICENSES
        # Go 工具鏈版本不影響模組清單；相依套件更新後以 android_release.py build 重新產生。
        self.assertEqual(saved.read_text(encoding='utf-8'), generated.read_text(encoding='utf-8'))


if __name__ == '__main__':
    unittest.main()
