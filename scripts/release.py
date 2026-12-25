#!/usr/bin/env python3
"""YourDesk 跨平台建置、macOS DMG／Windows Portable ZIP／WinPE 實驗性 ZIP／Linux 命令列封裝。"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import plistlib
import re
import shlex
import shutil
import subprocess
import sys
import tempfile
import time
import zipfile
from datetime import datetime
from zoneinfo import ZoneInfo
import turbojpeg
import ffmpeg
import opus
import windows_runtime
import macos_build

ROOT = Path(__file__).resolve().parent.parent
DIST = ROOT / 'dist'
DEFAULT_TARGETS = 'darwin/arm64,windows/x64,windows/arm64,winpe/x64,linux/x64,linux/arm64'
SUPPORTED_TARGETS = {'darwin/arm64', 'windows/amd64', 'windows/arm64', 'winpe/amd64', 'linux/amd64', 'linux/arm64'}
RELEASE_NOTE_LANGUAGES = ('zh-Hant', 'en', 'ja', 'ko')


def internal_target(target):
    # 對外統一 x64，編譯時仍使用 Go 要求的 amd64；相容既有建置設定。
    return target.removesuffix('/x64') + '/amd64' if target.endswith('/x64') else target


def public_target(target):
    return target.removesuffix('/amd64') + '/x64' if target.endswith('/amd64') else target


def platform_folder(target):
    return public_target(target).replace('darwin/', 'macos/').replace('/', '-')


def run(args, env=None, cwd=ROOT):
    subprocess.run([str(a) for a in args], cwd=cwd, env=env, check=True)


def capture(args, env=None):
    return subprocess.check_output(args, cwd=ROOT, env=env, text=True).strip()


def is_filesystem_metadata(path):
    return any(part.startswith('._') or part == '.DS_Store' for part in Path(path).parts)


def ignore_filesystem_metadata(_directory, names):
    return [name for name in names if is_filesystem_metadata(name)]


def manifest(folder):
    lines = []
    for item in sorted(folder.rglob('*')):
        if (item.is_file() and not item.is_symlink() and item.name != 'SHA256SUMS'
                and not is_filesystem_metadata(item.relative_to(folder))):
            lines.append(f'{hashlib.sha256(item.read_bytes()).hexdigest()}  {item.relative_to(folder)}\n')
    (folder / 'SHA256SUMS').write_text(''.join(lines))


def copy_release_notes(release):
    """每次 Release 將四種語言的使用者更新重點放到資產根目錄。"""
    for language in RELEASE_NOTE_LANGUAGES:
        source = ROOT / f'release_{language}.note'
        if not source.is_file():
            raise ValueError(f'缺少 {source.name}；每次 Release 必須提供更新重點')
        lines = [line.strip() for line in source.read_text(encoding='utf-8').splitlines() if line.strip()]
        if not 1 <= len(lines) <= 3:
            raise ValueError(f'{source.name} 必須只包含 1 至 3 個更新重點')
        (release / source.name).write_text('\n'.join(lines) + '\n', encoding='utf-8')


def copy_notes_to_folder(folder, release):
    for language in RELEASE_NOTE_LANGUAGES:
        shutil.copy2(release / f'release_{language}.note', folder / f'release_{language}.note')


def version_name(version):
    if not re.fullmatch(r'1\.\d{2}\.\d{4} build \d{4}', version):
        raise ValueError('版本格式必須為 1.YY.MMDD build HHmm')
    return version.replace(' build ', '-build-')


def windows_tool(arch, kind):
    prefix = 'x86_64' if arch == 'amd64' else 'aarch64'
    suffixes = {'CC': ('gcc', 'clang'), 'CXX': ('g++', 'clang++'), 'WINDRES': ('windres',)}[kind]
    names = [f'{prefix}-w64-mingw32-{suffix}' for suffix in suffixes]
    for name in names:
        found = shutil.which(name)
        if found:
            return found
    # 可攜式工具鏈僅存在本機；不將編譯器或個人路徑放入發行套件。
    root = Path(os.environ.get('YOURDESK_LLVM_MINGW', str(Path.home() / '.local/share/yourdesk/toolchains/llvm-mingw')))
    for name in names:
        candidate = root / 'bin' / name
        if candidate.is_file() and os.access(candidate, os.X_OK):
            return str(candidate)
    raise ValueError(f'windows/{arch} 缺少 {kind}；請安裝 LLVM-MinGW，或設定對應的 YOURDESK_{kind}_WINDOWS_{arch.upper()}（windres 使用 YOURDESK_WINDRES_{arch.upper()}）')


def environment(target, gui):
    system, arch = target.split('/')
    env = macos_build.environment(target, dict(os.environ, GOOS=system, GOARCH=arch, CGO_ENABLED='1' if gui else '0'))
    if not gui:
        return env
    host = capture(['go', 'env', 'GOHOSTOS'])
    suffix = target.replace('/', '_').upper()
    for key in ('CC', 'CXX', 'CGO_CFLAGS', 'CGO_CXXFLAGS', 'CGO_LDFLAGS', 'PKG_CONFIG_PATH'):
        if f'YOURDESK_{key}_{suffix}' in os.environ:
            env[key] = os.environ[f'YOURDESK_{key}_{suffix}']
    if system == 'darwin' and host != 'darwin':
        raise ValueError('macOS 桌面版須在 macOS 搭配 Xcode Command Line Tools 建置')
    if system == 'windows' and host != 'windows':
        for key in ('CC', 'CXX'):
            if key not in env:
                env[key] = windows_tool(arch, key)
        for key in ('CC', 'CXX'):
            if not shutil.which(shlex.split(env[key])[0]):
                raise ValueError(f'{target} 缺少 {env[key]}；請設定 YOURDESK_{key}_{suffix}')
    return macos_build.environment(target, env)


def compile_program(name, folder, target, version):
    system, _ = target.split('/')
    gui = system != 'linux' and name in ('client', 'remote')
    output = ('YourDesk' if name == 'desktop' else 'yourdesk-' + name) + ('.exe' if system == 'windows' else '')
    flags = f"-s -w -X 'yourdesk/internal/buildinfo.Version={version}'"
    if os.environ.get('YOURDESK_DIAGNOSTIC') == '1':
        flags += ' -X yourdesk/internal/authlog.Enabled=1'
    if system == 'windows':
        flags += ' -H=windowsgui'
    resource = None
    try:
        if system == 'windows':
            arch = target.split('/')[1]
            windres = os.environ.get('YOURDESK_WINDRES_' + arch.upper()) or windows_tool(arch, 'WINDRES')
            if not windres:
                raise ValueError(f'{target} 缺少 windres，無法嵌入圖示')
            resource = ROOT / 'cmd' / name / f'icon_windows_{arch}.syso'
            if resource.exists():
                existing = resource
                resource = None
                raise ValueError(f'資源檔已存在，拒絕覆寫：{existing}')
            icon = Path(os.environ.get('YOURDESK_WINDOWS_ICON_PATH', str(ROOT / 'assets/branding/yourdesk.ico'))).resolve()
            with tempfile.TemporaryDirectory(prefix='yourdesk-resource-') as temporary:
                source = Path(temporary) / 'icon.rc'
                shutil.copy2(icon, Path(temporary) / 'icon.ico')
                source.write_text('1 ICON "icon.ico"\n')
                run([windres, '-i', source, '-O', 'coff', '-o', resource], cwd=Path(temporary))
        env = environment(target, gui)
        tags = []
        if gui:
            env, source = turbojpeg.prepare(target, env)
            tags = ['-tags', 'turbojpeg']
            turbojpeg.copy_licenses(source, folder)
            if system in ('windows', 'darwin'):
                env, ffmpeg_prefix = ffmpeg.prepare(target, env)
                env, opus_source = opus.prepare(target, env)
                opus.copy_licenses(opus_source, folder)
                tags = ['-tags', 'turbojpeg,ffmpeg,opus']
                ffmpeg.copy_runtime(ffmpeg_prefix, folder)
        run(['go', 'build', *tags, '-buildvcs=false', '-trimpath', '-ldflags', flags, '-o', folder / output, './cmd/' + name], env)
        if system == 'darwin':
            macos_build.verify_binary(folder / output)
            libraries = [folder / name for name in macos_build.RUNTIME_LIBRARIES if (folder / name).exists()]
            run([ROOT / 'scripts/sign-local.sh', *libraries, folder / output])
    finally:
        if resource is not None:
            resource.unlink(missing_ok=True)


def signing_identity():
    identity = os.environ.get('YOURDESK_CODESIGN_IDENTITY')
    if not identity:
        identities = capture(['security', 'find-identity', '-v', '-p', 'codesigning'])
        match = re.search(r'"(Developer ID Application:[^"\n]+)"', identities)
        identity = match.group(1) if match else ''
        if identity:
            os.environ['YOURDESK_CODESIGN_IDENTITY'] = identity
    if not identity or identity == '-':
        raise ValueError('需要固定 Developer ID 簽章，不使用 ad-hoc')
    return identity


def notary_profile():
    profile = os.environ.get('YOURDESK_NOTARY_PROFILE')
    if not profile:
        raise ValueError('請設定 YOURDESK_NOTARY_PROFILE，指定本機 Keychain 的公證設定')
    return profile


def verify_notary_profile():
    profile = notary_profile()
    result = subprocess.run(
        ['xcrun', 'notarytool', 'history', '--keychain-profile', profile, '--output-format', 'json'],
        cwd=ROOT, capture_output=True, text=True)
    if result.returncode == 0:
        return
    detail = (result.stderr or result.stdout).strip()
    if 'No Keychain password item found for profile:' in detail:
        command = shlex.join(['xcrun', 'notarytool', 'store-credentials', profile])
        raise ValueError(
            f'找不到 Keychain 公證設定 {profile!r}，尚未開始建置或清理 dist。\n'
            f'請在本機終端機執行：\n  {command}\n'
            '依提示輸入 Apple 公證認證資料並儲存到 Keychain，再重新執行建置。\n'
            '若已使用其他 profile 名稱，請以 YOURDESK_NOTARY_PROFILE 指定。\n'
            '詳見 docs/BUILD.md 的「macOS 公證憑證設定」。')
    raise ValueError(f'Apple 公證設定 {profile!r} 驗證失敗（exit {result.returncode}）：\n{detail}')


def notarize(target):
    print(f'提交 Apple 公證：{target.name}', flush=True)
    result = capture(['xcrun', 'notarytool', 'submit', str(target), '--keychain-profile', notary_profile(), '--wait', '--output-format', 'json'])
    info = json.loads(result)
    if info.get('status') != 'Accepted':
        raise ValueError(f"Apple 公證未通過：{info.get('status')}；提交 ID：{info.get('id')}")
    print(f'Apple 公證通過：{target.name}', flush=True)


def staple(target):
    for attempt in range(10):
        result = subprocess.run(['xcrun', 'stapler', 'staple', str(target)], capture_output=True, text=True)
        if result.returncode == 0:
            run(['xcrun', 'stapler', 'validate', target])
            return
        if attempt < 9:
            time.sleep(6)
    raise ValueError(f'公證票根附加失敗：{target}\n{result.stderr}')


def notarize_app(app):
    run(['codesign', '--verify', '--deep', '--strict', app])
    valid = subprocess.run(['xcrun', 'stapler', 'validate', str(app)], capture_output=True).returncode == 0
    if not valid:
        with tempfile.TemporaryDirectory(prefix='yourdesk-notary-') as temporary:
            archive = Path(temporary) / 'YourDesk.zip'
            run(['ditto', '-c', '-k', '--sequesterRsrc', '--keepParent', app, archive])
            notarize(archive)
        staple(app)
    run(['spctl', '--assess', '--type', 'execute', '--verbose=2', app])


def mac_bundle(folder, version):
    app = folder / 'YourDesk.app'
    mac = app / 'Contents/MacOS'
    resources = app / 'Contents/Resources'
    mac.mkdir(parents=True)
    resources.mkdir()
    for name in ('YourDesk', 'yourdesk-client', 'yourdesk-remote'):
        shutil.copy2(folder / name, mac / name)
    frameworks = app / 'Contents/Frameworks'
    frameworks.mkdir()
    for name in ('libavcodec.62.dylib','libavutil.60.dylib','libswscale.9.dylib'):
        shutil.copy2(folder / name, frameworks / name)
    numeric = version.split(' build ')[0]
    info = dict(CFBundleIdentifier='com.yourdesk.desktop', CFBundleName='YourDesk',
                CFBundleDisplayName='YourDesk', CFBundlePackageType='APPL',
                # 直接啟動 Client。先開啟動器再以 exec 換成 Client，選單列會認不得這個程序，圖示永遠不出現。
                CFBundleExecutable='yourdesk-client', LSEnvironment={'YOURDESK_APP_LAUNCH': '1'},
                LSUIElement=True,  # 主視窗安裝選單後才登記到 Dock，避免子程序啟動時閃現。
                CFBundleShortVersionString=numeric, CFBundleVersion=numeric + '.' + version[-4:],
                CFBundleGetInfoString=version, NSHighResolutionCapable=True, LSMinimumSystemVersion=macos_build.MINIMUM_VERSION,
                NSScreenCaptureUsageDescription='YourDesk 需要擷取螢幕以提供遠端桌面。',
                NSNetworkVolumesUsageDescription='YourDesk 需要存取網路卷宗，讓 Finder 在您貼上時讀取遠端檔案。')
    icon = os.environ.get('YOURDESK_MAC_ICON_PATH')
    if icon:
        shutil.copy2(icon, resources / 'AppIcon.icns')
        info['CFBundleIconFile'] = 'AppIcon.icns'
    else:
        # 格式轉換沿用現有圖像；不重新生成品牌圖案。
        with tempfile.TemporaryDirectory(prefix='yourdesk-icon-') as temporary:
            iconset = Path(temporary) / 'AppIcon.iconset'
            iconset.mkdir()
            source = ROOT / 'internal/clientui/web/app-icon.png'
            for size in (16, 32, 128, 256, 512):
                for scale in (1, 2):
                    name = f'icon_{size}x{size}' + ('@2x' if scale == 2 else '') + '.png'
                    run(['sips', '-z', size * scale, size * scale, source, '--out', iconset / name])
            run(['iconutil', '-c', 'icns', iconset, '-o', resources / 'AppIcon.icns'])
        info['CFBundleIconFile'] = 'AppIcon.icns'
    copy_project_licenses(resources)
    if (folder / 'ThirdPartyLicenses').is_dir():
        shutil.copytree(folder / 'ThirdPartyLicenses', resources / 'ThirdPartyLicenses', dirs_exist_ok=True, ignore=ignore_filesystem_metadata)
    copy_model_licenses(resources)
    (app / 'Contents/Info.plist').write_bytes(plistlib.dumps(info))
    identity = signing_identity()
    import siri
    siri.build(app, numeric + '.' + version[-4:], identity)
    macos_build.verify_application(app)
    signing = ['--timestamp', '--options', 'runtime'] if identity != '-' else []
    for library in (frameworks / name for name in macos_build.RUNTIME_LIBRARIES):
        run(['codesign', '--force', '--sign', identity, *signing, library])
    for executable in (mac / name for name in ('YourDesk', 'yourdesk-client', 'yourdesk-remote')):
        run(['codesign', '--force', '--sign', identity, *signing, executable])
    run(['codesign', '--force', '--sign', identity, *signing, app])
    run(['codesign', '--verify', '--deep', '--strict', app])
    notarize_app(app)


PROJECT_LICENSE_FILES = ('LICENSE.md', 'LICENSE.en.md', 'LICENSE.ja.md', 'LICENSE.ko.md')


def copy_project_licenses(folder):
    for name in PROJECT_LICENSE_FILES:
        shutil.copy2(ROOT / name, folder / name)
    licenses = folder / "ThirdPartyLicenses"
    licenses.mkdir(exist_ok=True)
    for source in (ROOT / "docs/third-party").glob("*-LICENSE.txt"):
        if is_filesystem_metadata(source.name):
            continue
        destination = licenses / source.name
        # 模組快取的授權檔可能唯讀；重複封裝仍須能更新副本。
        if destination.exists():
            destination.chmod(destination.stat().st_mode | 0o200)
        shutil.copyfile(source, destination)


def copy_model_licenses(folder):
    licenses = folder / 'ThirdPartyLicenses'
    licenses.mkdir(exist_ok=True)
    shutil.copy2(ROOT / 'internal/superres/MODEL_LICENSE.txt', licenses / 'CoreML-SR-LICENSE.txt')
    shutil.copy2(ROOT / 'docs/FSR-LICENSE.txt', licenses / 'FSR-LICENSE.txt')
    for name in ('MODEL_LICENSE.txt', 'MODEL_SOURCE.md', 'MODEL_SHA256SUMS'):
        source = ROOT / 'internal/frameinterp' / name
        shutil.copy2(source, licenses / ('RIFE-' + name))


def go_license():
    root = Path(capture(['go', 'env', 'GOROOT'])).resolve()
    # 官方工具鏈置於 GOROOT；套件管理器可將授權檔移到安裝根目錄。
    # 僅接受本工具鏈目錄中的 Go 授權，避免誤帶其他產品的 LICENSE。
    for candidate in (root / 'LICENSE', root.parent / 'LICENSE'):
        if candidate.is_file() and 'The Go Authors' in candidate.read_text(encoding='utf-8'):
            return candidate
    raise ValueError('找不到目前 Go 工具鏈的授權檔，無法封裝 WinPE')


def compile_winpe(folder, version):
    env = environment('windows/amd64', False)
    common = ['-mod=readonly', '-tags', 'winpe']
    dependencies = capture(['go', 'list', *common, '-deps', './cmd/winpe'], env=env)
    if re.search(r'^(github.com/(tailscale/tailcat|webview/)|tailscale.com/|yourdesk/internal/(winmedia|clientui)$)', dependencies, re.MULTILINE):
        raise ValueError('WinPE 建置含有不允許的桌面或 Tailcat 相依')
    flags = f"-s -w -H=windowsgui -X 'main.rescueVersion=YourDesk {version} WinPE Experimental'"
    run(['go', 'build', *common, '-trimpath', '-ldflags', flags,
         '-o', folder / 'yourdesk-winpe.exe', './cmd/winpe'], env=env)
    for name in ('start-yourdesk.cmd', 'README.md'):
        shutil.copy2(ROOT / 'packaging/winpe' / name, folder / name)
    copy_project_licenses(folder)
    licenses = folder / 'ThirdPartyLicenses'
    licenses.mkdir(exist_ok=True)
    shutil.copy2(go_license(), licenses / 'Go-LICENSE')
    modules = capture(['go', 'list', *common, '-deps', '-f',
                       '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}}@{{.Module.Version}}|{{.Module.Dir}}{{end}}{{end}}',
                       './cmd/winpe'], env=env)
    for module in sorted(set(modules.splitlines())):
        if not module.strip():
            continue
        name, directory = module.split('|', 1)
        for pattern in ('LICENSE', 'LICENSE.*', 'COPYING', 'NOTICE'):
            for source in Path(directory).glob(pattern):
                if source.is_file():
                    shutil.copy2(source, licenses / (name.replace('/', '__') + '-' + source.name))
    manifest(folder)


def winpe_zip(folder, stem):
    # 僅封裝已知 payload，重複打包不會把上一份 ZIP 放入新 ZIP。
    payload = [folder / name for name in ('yourdesk-winpe.exe', 'start-yourdesk.cmd', 'README.md', 'ThirdPartyLicenses', *PROJECT_LICENSE_FILES)]
    if any(not item.exists() for item in payload):
        raise ValueError('WinPE 產物不完整，請重新建置')
    with tempfile.TemporaryDirectory(prefix='.winpe-pack-', dir=folder.parent) as temporary:
        stage = Path(temporary)
        package = stage / stem
        package.mkdir()
        for source in payload:
            if source.is_dir():
                shutil.copytree(source, package / source.name, ignore=ignore_filesystem_metadata)
            else:
                shutil.copy2(source, package / source.name)
        manifest(package)
        archive = stage / (stem + '.zip')
        with zipfile.ZipFile(archive, 'w', zipfile.ZIP_DEFLATED, compresslevel=9) as output:
            for item in sorted(package.rglob('*')):
                if item.is_file() and not is_filesystem_metadata(item.relative_to(package)):
                    output.write(item, item.relative_to(stage))
        os.replace(archive, folder / archive.name)
    return folder / (stem + '.zip')


def build_winpe_standalone(version):
    version_name(version)
    output = ROOT / '.local-run/winpe-dist'
    output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='.winpe-build-', dir=output) as temporary:
        folder = Path(temporary)
        compile_winpe(folder, version)
        archive = winpe_zip(folder, 'YourDesk-WinPE-x64-experimental')
        os.replace(archive, output / archive.name)
    print(output / 'YourDesk-WinPE-x64-experimental.zip')


def write_instructions(folder, system, version):
    copy_project_licenses(folder)
    # 舊套件重新封裝時一併移除重複說明，只保留各平台的 README。
    (folder / '使用說明.txt').unlink(missing_ok=True)
    if system == 'winpe':
        shutil.copy2(ROOT / 'packaging/winpe/README.md', folder / 'README.md')
        return
    if system != 'darwin':
        copy_model_licenses(folder)
    platform = {'darwin': 'macOS', 'windows': 'Windows', 'linux': 'Linux'}[system]
    instructions = ROOT / 'docs' / f'README-{platform}.txt'
    content = f'YourDesk {version}\n\n' + instructions.read_text(encoding='utf-8')
    (folder / 'README.txt').write_text(content, encoding='utf-8-sig')


def reset_dist():
    # 固定清理專案的 dist；目錄內的符號連結只移除連結本身。
    expected = ROOT / 'dist'
    if DIST != expected or DIST.is_symlink() or DIST.resolve() != expected.absolute():
        raise ValueError(f'拒絕清理非預期的 dist 路徑：{DIST}')
    if DIST.exists() and not DIST.is_dir():
        raise ValueError(f'dist 不是目錄：{DIST}')
    DIST.mkdir(exist_ok=True)
    for item in DIST.iterdir():
        if item.is_symlink() or not item.is_dir():
            item.unlink()
        else:
            shutil.rmtree(item)
    print(f'已清空：{DIST}', flush=True)


def build(version, targets):
    version_name(version)  # 在清理既有產物前驗證版本格式。
    release = DIST
    selected = list(dict.fromkeys(internal_target(t.strip()) for t in targets.split(',')))
    if not selected or any(t not in SUPPORTED_TARGETS for t in selected):
        raise ValueError('不支援的建置目標；macOS 僅支援 arm64，Windows 支援 x64、arm64，WinPE 實驗版支援 x64；Linux 命令列版支援 x64、arm64')
    # 預先確認原生 UI 工具鏈，禁止用 CGO=0 產生缺少介面的桌面版。
    for target in selected:
        if target == 'winpe/amd64':
            environment('windows/amd64', False)
        else:
            environment(target, not target.startswith('linux/'))
    if 'darwin/arm64' in selected:
        signing_identity()
        verify_notary_profile()
    reset_dist()
    with tempfile.TemporaryDirectory(prefix='.yourdesk-build-', dir=DIST) as temporary:
        stage = Path(temporary)
        for target in selected:
            print(f'建置 {public_target(target)}：{version}', flush=True)
            system, arch = target.split('/')
            folder = stage / platform_folder(target)
            folder.mkdir()
            if system == 'darwin':
                # 中間執行檔只留在暫存目錄，Apple 發行目錄僅放 App／DMG。
                with tempfile.TemporaryDirectory(prefix='yourdesk-macos-bin-') as temporary:
                    binaries = Path(temporary)
                    for name in ('client', 'remote', 'desktop'):
                        compile_program(name, binaries, target, version)
                    mac_bundle(binaries, version)
                    shutil.move(str(binaries / 'YourDesk.app'), folder / 'YourDesk.app')
            elif system == 'winpe':
                compile_winpe(folder, version)
            else:
                # Linux 套件提供無桌面 Host；remote 含 Ebiten，不能以 CGO=0 編譯。
                programs = ('client',) if system == 'linux' else ('client', 'remote', 'desktop')
                for name in programs:
                    compile_program(name, folder, target, version)
                write_instructions(folder, system, version)
                manifest(folder)
        (stage / 'release.json').write_text(json.dumps(dict(version=version, targets=[public_target(t) for t in selected]), indent=2))
        manifest(stage)
        # 平台目錄直接位於 dist；中繼資料最後發布，供 --no-build 判斷建置完成。
        for item in stage.iterdir():
            if item.name != "release.json" and not is_filesystem_metadata(item.name):
                os.rename(item, release / item.name)
        os.rename(stage / "release.json", release / "release.json")
    native = capture(['go', 'env', 'GOHOSTOS']) + '/' + capture(['go', 'env', 'GOHOSTARCH'])
    if native in selected:
        folder = release / platform_folder(native)
        (ROOT / 'bin').mkdir(exist_ok=True)
        if native.startswith('darwin/'):
            folder = folder / 'YourDesk.app/Contents/MacOS'
        binaries = list(folder.iterdir())
        if native.startswith('darwin/'):
            binaries += list((folder.parent / 'Frameworks').glob('*.dylib'))
        for binary in binaries:
            if is_filesystem_metadata(binary.name):
                continue
            if binary.is_file() and (binary.name.startswith('yourdesk-') or binary.name in ('YourDesk', 'YourDesk.exe') or binary.suffix == '.dylib'):
                # 不覆寫執行中程序映射的 inode，避免 macOS 簽章頁面失效。
                # 暫存檔與目的檔位於同一檔案系統，以原子替換發布完整檔案。
                with tempfile.TemporaryDirectory(prefix='.release-', dir=ROOT / 'bin') as temporary:
                    replacement = Path(temporary) / binary.name
                    shutil.copy2(binary, replacement)
                    os.replace(replacement, ROOT / 'bin' / binary.name)
    print(f'建置完成：{release}', flush=True)
    return release


def clean_apple_output(folder):
    # 同時相容先前版本的 --no-build，移除舊流程留下的附屬檔案。
    for name in ('YourDesk', 'yourdesk-client', 'yourdesk-remote', 'yourdesk-server', '使用說明.txt', 'SHA256SUMS'):
        item = folder / name
        if item.is_file() or item.is_symlink():
            item.unlink()


def windows_installer(folder, stem, version, arch):
    windows_runtime.validate(folder, ('YourDesk.exe', 'yourdesk-client.exe', 'yourdesk-remote.exe'))
    compiler = os.environ.get('YOURDESK_MAKENSIS') or shutil.which('makensis')
    if not compiler:
        raise ValueError('Windows 封裝需要 NSIS：macOS 執行 brew install nsis；Windows 安裝 NSIS 並將 makensis 加入 PATH，或設定 YOURDESK_MAKENSIS')
    parts = re.fullmatch(r'1\.(\d{2})\.(\d{4}) build (\d{4})', version)
    numeric = '1.' + '.'.join(str(int(part)) for part in parts.groups())
    output = folder / (stem + '-setup.exe')
    with tempfile.TemporaryDirectory(prefix='.installer-', dir=folder) as temporary:
        staged = Path(temporary) / output.name
        marker = Path(temporary) / 'YourDesk.installed'
        marker.touch()
        run([compiler, '-V2', f'-DPAYLOAD_DIR={folder.resolve()}',
             f'-DMARKER_FILE={marker.resolve()}',
             f'-DOUTPUT_FILE={staged.resolve()}', f'-DAPP_VERSION={version}',
             f'-DNUMERIC_VERSION={numeric}', f'-DAPP_ARCH={arch}',
             ROOT / 'scripts/windows-installer.nsi'])
        os.replace(staged, output)
    old_zip = folder / (stem + '.zip')
    if old_zip.exists():
        old_zip.unlink()


def windows_service_zip(folder, stem, version, arch):
    # 服務只載入此專用套件；普通使用者安裝器不能以 SYSTEM 執行。
    files = ('yourdesk-client.exe', *windows_runtime.FFMPEG_DLLS)
    windows_runtime.validate(folder, ('yourdesk-client.exe',))
    with tempfile.TemporaryDirectory(prefix='yourdesk-service-') as temporary:
        stage = Path(temporary)
        archive = stage / (stem + '-service.zip')
        with zipfile.ZipFile(archive, 'w', zipfile.ZIP_DEFLATED, compresslevel=9) as output:
            output.writestr('manifest.json', json.dumps({
                'version': version, 'architecture': arch, 'protocol': 1}))
            for name in files:
                output.write(folder / name, name)
            for item in sorted((folder / 'ThirdPartyLicenses').rglob('*')):
                if item.is_file() and not is_filesystem_metadata(item.relative_to(folder)):
                    output.write(item, item.relative_to(folder))
        shutil.copy2(archive, folder / archive.name)
    return folder / archive.name


def windows_portable_zip(folder, stem, version):
    # 明列執行時內容，避免把舊安裝程式或 ZIP 再包入免安裝版。
    programs = ('YourDesk.exe', 'yourdesk-client.exe', 'yourdesk-remote.exe')
    windows_runtime.validate(folder, programs)
    payload = (*programs, *windows_runtime.FFMPEG_DLLS,
               'release_zh-Hant.note', 'release_en.note', 'release_ja.note', 'release_ko.note',
               'LICENSE.md', 'LICENSE.en.md', 'LICENSE.ja.md', 'LICENSE.ko.md',
               'ThirdPartyLicenses')
    with tempfile.TemporaryDirectory(prefix='yourdesk-portable-') as temporary:
        stage = Path(temporary)
        package = stage / 'YourDesk'
        package.mkdir()
        for name in payload:
            source = folder / name
            if source.is_dir():
                shutil.copytree(source, package / name, ignore=ignore_filesystem_metadata)
            else:
                shutil.copy2(source, package / name)
        write_instructions(package, 'windows', version)
        manifest(package)
        archive = stage / (stem + '-portable.zip')
        with zipfile.ZipFile(archive, 'w', zipfile.ZIP_DEFLATED, compresslevel=9) as output:
            for item in sorted(package.rglob('*')):
                if item.is_file() and not is_filesystem_metadata(item.relative_to(package)):
                    output.write(item, item.relative_to(stage))
        shutil.copy2(archive, folder / archive.name)
    return folder / archive.name


def pack(release, targets=None):
    metadata = json.loads((release / 'release.json').read_text())
    version = metadata['version']
    copy_release_notes(release)
    selected = list(dict.fromkeys(internal_target(t) for t in (targets if targets is not None else metadata['targets'])))
    if not selected or any(t not in SUPPORTED_TARGETS for t in selected):
        raise ValueError('封裝目標不支援；macOS 僅支援 arm64，請重新建置')
    for target in selected:
        system, arch = target.split('/')
        folder = release / platform_folder(target)
        legacy = release / target.replace('darwin/', 'macos/').replace('/', '-')
        if not folder.exists() and legacy != folder and legacy.is_dir() and not legacy.is_symlink():
            legacy.rename(folder)
        write_instructions(folder, system, version)
        copy_notes_to_folder(folder, release)
        stem = f'YourDesk-{version_name(version)}-{folder.name}'
        if system == 'darwin':
            macos_build.verify_application(folder / 'YourDesk.app')
            with tempfile.TemporaryDirectory(prefix='yourdesk-dmg-') as temporary:
                stage = Path(temporary)
                app = stage / 'YourDesk.app'
                shutil.copytree(folder / 'YourDesk.app', app, ignore=ignore_filesystem_metadata)
                for language in RELEASE_NOTE_LANGUAGES:
                    shutil.copy2(folder / f'release_{language}.note', app / 'Contents' / 'Resources' / f'release_{language}.note')
                shutil.copy2(folder / 'README.txt', stage / 'README.txt')
                copy_project_licenses(stage)
                identity = signing_identity()
                # 更新重點屬於受簽章保護的資源；變更後重新簽署外層 App。
                run(['codesign', '--force', '--timestamp', '--options', 'runtime', '--sign', identity, app])
                notarize_app(app)
                (stage / 'Applications').symlink_to('/Applications')
                output = folder / (stem + '.dmg')
                # LZMA 映像由 macOS 10.15 起支援；產品最低版本為 macOS 13。
                run(['hdiutil', 'create', '-volname', 'YourDesk', '-srcfolder', stage, '-ov', '-format', 'ULMO', output])
                run(['codesign', '--force', '--timestamp', '--sign', identity, output])
                run(['codesign', '--verify', '--strict', output])
                notarize(output)
                staple(output)
                run(['spctl', '--assess', '--type', 'open', '--context', 'context:primary-signature', '--verbose=2', output])
        elif system == 'windows':
            # 公開下載預設提供免安裝 ZIP；NSIS 待簽章流程就緒後再按需產生。
            if os.environ.get('YOURDESK_WINDOWS_INSTALLER') == '1':
                windows_installer(folder, stem, version, arch)
            else:
                for previous in folder.glob('YourDesk-*-setup.exe'):
                    previous.unlink()
            windows_service_zip(folder, stem, version, arch)
            windows_portable_zip(folder, stem, version)
        elif system == 'linux':
            for pattern in ('YourDesk-*.tar.gz', 'YourDesk-*.zip'):
                for previous in folder.glob(pattern):
                    previous.unlink()
            manifest(folder)
            with tempfile.TemporaryDirectory(prefix='yourdesk-linux-') as temporary:
                archive = Path(temporary) / (stem + '-cli.zip')
                with zipfile.ZipFile(archive, 'w', zipfile.ZIP_DEFLATED, compresslevel=9) as output:
                    for item in sorted(folder.rglob('*')):
                        if item.is_file() and not is_filesystem_metadata(item.relative_to(folder)):
                            output.write(item, item.relative_to(folder.parent))
                shutil.move(archive, folder / archive.name)
        elif system == 'winpe':
            winpe_zip(folder, stem + '-experimental')
        if system == 'darwin':
            clean_apple_output(folder)
        else:
            manifest(folder)
    metadata['targets'] = [public_target(internal_target(t)) for t in metadata['targets']]
    (release / 'release.json').write_text(json.dumps(metadata, indent=2))
    manifest(release)
    print(f'封裝完成：{release}')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('mode', choices=('build', 'pack', 'winpe'))
    parser.add_argument('--no-build', action='store_true', help='使用 dist 中已完成的建置產物打包')
    args = parser.parse_args()
    if DIST.is_symlink():
        raise ValueError('dist 不可為符號連結')
    version = os.environ.get('YOURDESK_VERSION')
    if args.mode == 'winpe':
        if args.no_build:
            raise ValueError('winpe 獨立建置不接受 --no-build')
        build_winpe_standalone(version or datetime.now(ZoneInfo('Asia/Taipei')).strftime('1.%y.%m%d build %H%M'))
        return
    if args.mode == 'pack' and args.no_build:
        release = DIST
        metadata_path = release / 'release.json'
        if not metadata_path.is_file() or metadata_path.is_symlink():
            raise ValueError('找不到 dist/release.json，請先執行 buildMac.command、buildWin.command 或 buildLinux.command；舊版版本子目錄需重新建置')
        metadata = json.loads(metadata_path.read_text())
        if version:
            version_name(version)
            if metadata.get('version') != version:
                raise ValueError('指定版本與 dist 現有建置版本不同，請重新建置')
    else:
        version = version or datetime.now(ZoneInfo('Asia/Taipei')).strftime('1.%y.%m%d build %H%M')
        release = build(version, os.environ.get('YOURDESK_BUILD_TARGETS', DEFAULT_TARGETS))
    if args.mode == 'pack':
        pack(release)


if __name__ == '__main__':
    try:
        main()
    except (ValueError, OSError, subprocess.CalledProcessError) as error:
        print(f'錯誤：{error}', file=sys.stderr)
        sys.exit(1)
