from pathlib import Path
import struct
import tempfile
import unittest
import zipfile

import android_apk_classes as apk_classes


def manifest(strings, utf8):
    """只含字串表的 AndroidManifest.xml。"""
    offsets, body = [], b''
    for value in strings:
        offsets.append(len(body))
        if utf8:
            data = value.encode()
            size = bytes([len(data)]) if len(data) < 0x80 else bytes([0x80 | len(data) >> 8, len(data) & 0xff])
            body += size + size + data + b'\0'
        else:
            body += struct.pack('<H', len(value)) + value.encode('utf-16-le') + b'\0\0'
    start = 28 + 4 * len(strings)
    pool = struct.pack('<HHIIIIII', 1, 28, start + len(body), len(strings), 0, 0x100 if utf8 else 0, start, 0)
    pool += struct.pack(f'<{len(strings)}I', *offsets) + body
    return struct.pack('<HHI', 3, 8, 8 + len(pool)) + pool


def dex(classes):
    """classes 為 {名稱: (是否為介面, 建構子的參數，None 表示沒有建構子)}。"""
    strings = ['<init>', 'V', 'VL'] + ['L' + name.replace('.', '/') + ';' for name in classes]
    types = list(range(3, len(strings)))
    at = 112
    layout = {}
    for name, size, count in (('string', 4, len(strings)), ('type', 4, len(types)), ('proto', 12, 2),
                              ('method', 8, sum(c[1] is not None for c in classes.values())), ('class', 32, len(classes))):
        layout[name] = (count, at)
        at += size * count
    data, offsets = b'', []
    for value in strings:
        offsets.append(at + len(data))
        data += bytes([len(value)]) + value.encode() + b'\0'
    header = bytearray(112)
    for name, position in (('string', 56), ('type', 64), ('proto', 72), ('method', 88), ('class', 96)):
        struct.pack_into('<II', header, position, *layout[name])
    body = struct.pack(f'<{len(strings)}I', *offsets) + struct.pack(f'<{len(types)}I', *types)
    body += struct.pack('<III', 1, 0, 0) + struct.pack('<III', 2, 0, 1)  # ()V 與 (L…)V
    for index, (_, parameters) in enumerate(classes.values()):
        if parameters is not None:
            body += struct.pack('<HHI', index, 1 if parameters else 0, 0)
    for index, (interface, _) in enumerate(classes.values()):
        body += struct.pack('<II', index, 0x200 if interface else 1) + bytes(24)
    return bytes(header) + body + data


class NamedClassTests(unittest.TestCase):
    def check(self, names, *dexes, utf8=True):
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / 'app.apk'
            with zipfile.ZipFile(path, 'w') as archive:
                archive.writestr('AndroidManifest.xml', manifest(names, utf8))
                for index, classes in enumerate(dexes):
                    archive.writestr(f'classes{index + 1 if index else ""}.dex', dex(classes))
            return apk_classes.verify(path)

    def test_constructors_found_across_dex_files_and_encodings(self):
        names = ['com.example.Main', 'com.google.firebase.components:com.example.Registrar', 'com.example.Outer$Inner',
                 'com.example.Contract', 'android', 'com.example.action.SAVE_PROFILE', 'com.example.version', '中文']
        for utf8 in (True, False):
            with self.subTest(utf8=utf8):
                self.assertEqual(self.check(names, {'com.example.Main': (False, '')},
                                            {'com.example.Registrar': (False, ''), 'com.example.Outer$Inner': (False, ''),
                                             'com.example.Contract': (True, None)}, utf8=utf8), 4)

    def test_missing_class_or_constructor_is_rejected(self):
        for label, classes in (('沒有類別', {'com.example.Other': (False, '')}),
                               ('沒有建構子', {'com.example.Registrar': (False, None)}),
                               ('只有帶參數的建構子', {'com.example.Registrar': (False, 'x')})):
            with self.subTest(label), self.assertRaisesRegex(ValueError, 'com.example.Registrar'):
                self.check(['com.google.firebase.components:com.example.Registrar'], classes)

    def test_long_names_and_unusable_manifest(self):
        name = 'com.example.' + 'a' * 120 + '.Main'
        with self.assertRaisesRegex(ValueError, 'Main'):
            self.check([name], {'com.example.Other': (False, '')})
        with self.assertRaisesRegex(ValueError, '找不到任何類別'):
            self.check(['android'], {'com.example.Other': (False, '')})
        with self.assertRaisesRegex(ValueError, '格式不符'):
            list(apk_classes.manifest_strings(b'<manifest/>' * 8))


if __name__ == '__main__':
    unittest.main()
