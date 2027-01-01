"""確認 APK 設定檔中由系統或函式庫以名稱建立的類別，在精簡程式碼後仍存在，而且保有無參數的建構子。

這類類別沒有程式碼直接使用，精簡時漏掉也能正常建置與啟動，要到使用該功能（例如掃描 QR）才會失敗。
"""
import re
import struct
import zipfile

CLASS_NAME = re.compile(r'^(?:[\w.]+:)?((?:[a-z]\w*\.)+[A-Z]\w*(?:\$\w+)*)$')
INTERFACE = 0x200


def manifest_strings(data):
    """二進位 AndroidManifest.xml 的字串表。"""
    if len(data) < 36 or struct.unpack_from('<H', data, 8)[0] != 1:
        raise ValueError('AndroidManifest.xml 格式不符')
    count, _, flags, start = struct.unpack_from('<IIII', data, 16)
    for index in range(count):
        offset = 8 + start + struct.unpack_from('<I', data, 36 + index * 4)[0]
        if flags & 0x100:  # UTF-8：先是字元數，再是位元組數，各為一或兩個位元組。
            offset += 2 if data[offset] & 0x80 else 1
            size = data[offset]
            offset += 1
            if size & 0x80:
                size = (size & 0x7f) << 8 | data[offset]
                offset += 1
            yield data[offset:offset + size].decode('utf-8', 'replace')
        else:
            size = struct.unpack_from('<H', data, offset)[0]
            offset += 2
            if size & 0x8000:
                size = (size & 0x7fff) << 16 | struct.unpack_from('<H', data, offset)[0]
                offset += 2
            yield data[offset:offset + size * 2].decode('utf-16-le', 'replace')


def dex_classes(data):
    """返回 {類別名稱: 是否為介面} 與具有無參數建構子的類別名稱。"""
    strings, types, protos, methods, classes = (struct.unpack_from('<II', data, at) for at in (56, 64, 72, 88, 96))

    def text(index):
        offset = struct.unpack_from('<I', data, strings[1] + index * 4)[0]
        while data[offset] & 0x80:
            offset += 1
        return data[offset + 1:data.index(b'\0', offset + 1)].decode('utf-8', 'replace')

    def type_name(index):
        return text(struct.unpack_from('<I', data, types[1] + index * 4)[0])[1:-1].replace('/', '.')

    plain = set()
    for index in range(protos[0]):
        shorty, _, parameters = struct.unpack_from('<III', data, protos[1] + index * 12)
        if parameters == 0 and text(shorty) == 'V':
            plain.add(index)
    defined = {}
    for index in range(classes[0]):
        kind, access = struct.unpack_from('<II', data, classes[1] + index * 32)
        defined[type_name(kind)] = bool(access & INTERFACE)
    constructed = set()
    for index in range(methods[0]):
        kind, proto, name = struct.unpack_from('<HHI', data, methods[1] + index * 8)
        if proto in plain and text(name) == '<init>':
            constructed.add(type_name(kind))
    return defined, constructed


def missing_classes(apk):
    with zipfile.ZipFile(apk) as archive:
        names = {match.group(1) for value in manifest_strings(archive.read('AndroidManifest.xml'))
                 if (match := CLASS_NAME.match(value)) and not match.group(1).rsplit('.', 1)[1].isupper()}
        defined, constructed = {}, set()
        for member in archive.namelist():
            if re.fullmatch(r'classes\d*\.dex', member):
                found, ready = dex_classes(archive.read(member))
                defined.update(found)
                constructed |= ready
    return sorted(name for name in names if not defined.get(name) and name not in constructed), len(names)


def verify(apk):
    missing, count = missing_classes(apk)
    if missing:
        raise ValueError('精簡後的 APK 缺少設定檔以名稱建立的類別或其建構子：' + '、'.join(missing))
    if not count:
        raise ValueError('APK 設定檔中找不到任何類別名稱，無法檢查精簡結果')
    return count
