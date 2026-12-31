"""彙整執行檔實際使用的 Go 模組授權；多數授權要求散布執行檔時附上版權聲明與全文。"""
import os
from pathlib import Path
import re
import subprocess

FILE_NAME = 'Go-modules-LICENSES.txt'
LICENSE = re.compile(r'(licen[sc]e|copying|notice|patents|copyright|unlicense)([.-].*)?', re.IGNORECASE)
FORMAT = '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}}\t{{.Module.Version}}\t{{.Module.Dir}}\t{{.Dir}}{{end}}{{end}}'
HEADER = '''YourDesk 使用的 Go 標準程式庫與模組，依各自的授權提供。
The Go standard library and modules used by YourDesk are provided under their own licenses.
'''


def license_files(folder):
    return sorted(item for item in folder.iterdir()
                  if item.is_file() and item.suffix != '.go' and LICENSE.fullmatch(item.name))


def toolchain(go='go', env=None, cwd=None):
    root = Path(subprocess.check_output([go, 'env', 'GOROOT'], env=env, cwd=cwd, text=True).strip()).resolve()
    # 官方工具鏈置於 GOROOT；套件管理器可將授權檔移到安裝根目錄。
    # 僅接受本工具鏈目錄中的 Go 授權，避免誤帶其他產品的 LICENSE。
    for candidate in (root / 'LICENSE', root.parent / 'LICENSE'):
        if candidate.is_file() and 'The Go Authors' in candidate.read_text(encoding='utf-8'):
            return candidate
    raise ValueError('找不到目前 Go 工具鏈的授權檔，無法封裝')


def collect(packages, cwd, env=None, flags=(), go='go'):
    """回傳 {授權全文: [使用者]}；相同全文只保留一份。"""
    listed = subprocess.check_output([go, 'list', '-mod=readonly', *flags, '-deps', '-f', FORMAT, *packages],
                                     cwd=cwd, env=env, text=True)
    project = Path(cwd).resolve()
    found, seen = {toolchain(go, env, cwd).read_text(encoding='utf-8'): ['Go standard library']}, set()
    for line in sorted(set(filter(None, listed.splitlines()))):
        module, version, root, folder = line.split('\t')
        root, folder = Path(root).resolve(), Path(folder).resolve()
        modified = root.is_relative_to(project)
        if modified and not license_files(root):
            continue  # replace 指向的自行實作，屬於本專案；附有授權檔的是修改過的第三方模組。
        if not license_files(root):
            raise ValueError(f'{module} 沒有授權檔；請確認可否散布')
        # 模組內可能另含他人的程式，其授權放在該套件或上層目錄。
        for current in (folder, *folder.parents):
            for item in license_files(current):
                name = item.relative_to(root).as_posix()
                if (module, name) in seen:
                    continue
                seen.add((module, name))
                user = f'{module} {version}' + (' (modified)' if modified else '') + (f' ({name})' if '/' in name else '')
                text = item.read_text(encoding='utf-8', errors='replace').replace('\r\n', '\n').strip('\n') + '\n'
                users = found.setdefault(text, [])
                if user not in users:
                    users.append(user)
            if current == root:
                break
    return found


def write(target, packages, cwd, env=None, flags=(), go='go'):
    found = collect(packages, cwd, env, flags, go)
    parts = [HEADER]
    for text, users in sorted(found.items(), key=lambda item: item[1]):
        parts.append('\n' + '=' * 80 + '\n' + '\n'.join(users) + '\n' + '-' * 80 + '\n' + text)
    target.parent.mkdir(parents=True, exist_ok=True)
    temporary = target.with_name('.' + target.name + '.tmp')
    temporary.write_text(''.join(parts), encoding='utf-8')
    os.replace(temporary, target)
    return target
