"""Package a self-contained CPA Dock. Invoke from any directory; build serially."""
import argparse
import hashlib
import io
import json
import os
from pathlib import Path, PurePosixPath
import plistlib
import re
import shutil
import subprocess
import tarfile
import urllib.request
import zipfile

ROOT = Path(__file__).resolve().parents[1]
BUILD = ROOT / 'build'
CACHE = BUILD / 'cache'
DIST = ROOT / 'dist'
PKG = ROOT / 'packaging'
LOCK = json.loads((PKG / 'release-lock.json').read_text(encoding='utf-8'))
VERSION = '0.2.0'
WIN = os.name == 'nt'


def run(cmd, **kw):
    subprocess.run([str(c) for c in cmd], check=True, cwd=ROOT, **kw)


def asset(name):
    ref = LOCK[name]
    f = CACHE / name
    if f.parent != CACHE or not ref['url'].startswith('https://github.com/'):
        raise ValueError('Bad release record')
    CACHE.mkdir(parents=True, exist_ok=True)
    if not f.exists():
        print('Downloading', name, flush=True)
        with urllib.request.urlopen(ref['url'], timeout=120) as res:
            if not res.url.startswith('https://'):
                raise ValueError('Insecure redirect')
            body = res.read(180 * 1024 * 1024)
        if hashlib.sha256(body).hexdigest() != ref['sha256']:
            raise ValueError('Bad download: ' + name)
        f.write_bytes(body)
    if hashlib.sha256(f.read_bytes()).hexdigest() != ref['sha256']:
        raise ValueError('Untrusted local release: ' + name)
    return f


def prepare(system, arch):
    platform = 'linux' if system == 'android' else system
    machine = 'aarch64' if arch == 'arm64' else 'amd64'
    suffix = f'_{platform}_{machine}.' + ('zip' if platform == 'windows' else 'tar.gz')
    core, = [name for name in LOCK if name.endswith(suffix)]
    payload = BUILD / 'payload'
    payload.mkdir(parents=True, exist_ok=True)
    manifest = {}
    for kind, item in [('core', core), ('panel', 'management.html')]:
        src = asset(item)
        shutil.copyfile(src, payload / (kind + '.bin'))
        manifest[kind] = dict(name=item, size=src.stat().st_size,
                              version=LOCK[item]['version'], sha256=LOCK[item]['sha256'])
    (payload / 'manifest.json').write_text(json.dumps(manifest), encoding='utf-8')


def compile_bin(system, arch, dest):
    prepare(system, arch)
    dest.parent.mkdir(parents=True, exist_ok=True)
    env = dict(os.environ, GOOS=system, GOARCH=arch, CGO_ENABLED='0')
    ld = '-s -w'
    icon = None
    if system == 'windows':
        tool = BUILD / 'tools' / ('rsrc.exe' if WIN else 'rsrc')
        if not tool.exists():
            tool.parent.mkdir(parents=True, exist_ok=True)
            run(['go', 'install', 'github.com/akavel/rsrc@v0.10.2'],
                env=dict(os.environ, GOBIN=str(tool.parent)))
        icon = ROOT / f'icon_windows_{arch}.syso'
        if icon.exists():
            raise FileExistsError(icon)
        run([tool, '-arch', arch, '-ico', PKG / 'app.ico', '-manifest', PKG / 'app.manifest', '-o', icon])
        ld += ' -H=windowsgui'
    try:
        run(['go', 'build', '-tags', 'shipped', '-trimpath', '-buildvcs=false',
             '-ldflags', ld, '-o', dest, '.'], env=env)
    finally:
        if icon is not None:
            icon.unlink(missing_ok=True)


def mac(arch):
    exe = BUILD / ('CPA-Dock-darwin-' + arch)
    compile_bin('darwin', arch, exe)
    info = dict(CFBundleName='CPA Dock', CFBundleDisplayName='CPA Dock',
                CFBundleIdentifier='top.venuslee.cpadock', CFBundleVersion='2',
                CFBundleShortVersionString=VERSION, CFBundleExecutable='CPA-Dock',
                CFBundlePackageType='APPL', CFBundleIconFile='app.icns',
                LSMinimumSystemVersion='12.0', LSUIElement=True,
                NSHighResolutionCapable=True)
    filename = DIST / f'CPA-Dock-macOS-{arch}.zip'
    with zipfile.ZipFile(filename, 'w') as z:
        def put(name, data, mode=0o644):
            f = zipfile.ZipInfo(name)
            f.create_system = 3
            f.external_attr = (0o100000 | mode) << 16
            z.writestr(f, data, compress_type=zipfile.ZIP_DEFLATED)

        prefix = 'CPA Dock.app/Contents/'
        put(prefix+'Info.plist', plistlib.dumps(info))
        put(prefix+'MacOS/CPA-Dock', exe.read_bytes(), 0o755)
        put(prefix+'Resources/app.icns', (PKG/'app.icns').read_bytes())
        # Directly invoke the same executable to reopen an already-running instance.
        put('Open Console.command', b'#!/bin/sh\ncd "$(dirname "$0")" || exit 1\nexec "./CPA Dock.app/Contents/MacOS/CPA-Dock"\n', 0o755)
        put('Third-party notices.txt', (ROOT/'THIRD_PARTY.md').read_bytes())
    return filename


def android_runtime():
    base = BUILD / 'android'
    native = base/'native/arm64-v8a'
    native.mkdir(parents=True, exist_ok=True)
    assets = base/'assets'
    assets.mkdir(exist_ok=True)
    # Extract only runtime dependencies. Never package the reference app's
    # Java/Dex, settings, web injection, panel, backend or user accounts.
    with zipfile.ZipFile(asset('CLIProxy_2.4.apk')) as apk:
        for name in ['libproot.so', 'libproot_loader.so']:
            data = apk.read('lib/arm64-v8a/'+name)
            if data[:4] != b'\x7fELF' or data[18:20] != b'\xb7\0':
                raise ValueError('Not ARM64: '+name)
            (native/name).write_bytes(data)
        with zipfile.ZipFile(assets/'runtime.zip', 'w', compression=zipfile.ZIP_DEFLATED) as z:
            for name in ['libandroid-shmem.so', 'libtalloc.so.2']:
                z.writestr('lib/'+name, apk.read('assets/'+name))
            with tarfile.open(fileobj=io.BytesIO(apk.read('assets/rootfs.bin')),mode='r:gz') as tar:
                for item in tar:
                    p = PurePosixPath(item.name)
                    if p.is_absolute() or '..' in p.parts:
                        raise ValueError('Bad rootfs path')
                    if not item.isfile() or not p.parts or p.parts[0] not in ('lib','etc','usr'):
                        continue
                    z.writestr('rootfs/'+p.as_posix(),tar.extractfile(item).read())
                loader = 'lib/aarch64-linux-gnu/ld-linux-aarch64.so.1'
                z.writestr('rootfs/lib/ld-linux-aarch64.so.1',tar.extractfile('./'+loader).read())
    shutil.copyfile(ROOT/'THIRD_PARTY.md',assets/'THIRD_PARTY.txt')
    shutil.copyfile(ROOT/'docs/ANDROID_RUNTIME.md',assets/'ANDROID_RUNTIME.txt')
    for notice in (ROOT/'licenses').glob('*.txt'):
        target = assets/'licenses'/notice.name
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(notice,target)
    return native


def android(opts):
    if not opts.debug:
        import sign_android
        sign_android.check_store()
    if not 1 <= opts.version_code <= 2100000000 or not re.fullmatch(r'[0-9]+\.[0-9]+\.[0-9]+(?:[-.][A-Za-z0-9.]+)?',opts.version_name):
        raise ValueError('Invalid Android version')
    native = android_runtime()
    compile_bin('android','arm64',native/'libcpadock.so')
    cmd = [ROOT/'android'/('gradlew.bat' if WIN else 'gradlew'), '-p', 'android',
           '--no-daemon', f'-PdockVersionCode={opts.version_code}',
           f'-PdockVersionName={opts.version_name}', ':app:clean',
           ':app:assembleDebug' if opts.debug else ':app:assembleRelease']
    if opts.offline:
        cmd.append('--offline')
    run(cmd)
    apk = ROOT/'android/app/build/outputs/apk'
    if opts.debug:
        return Path(shutil.copyfile(apk/'debug/app-debug.apk',
                                    DIST/'CPA-Dock-Android-arm64-debug.apk'))
    unsigned = apk/'release/app-release-unsigned.apk'
    if sign_android.inspect_apk(unsigned) != (opts.version_code, opts.version_name):
        raise RuntimeError('Gradle built a different Android version')
    return sign_android.sign(unsigned, DIST/'CPA-Dock-Android-arm64.apk')


def main():
    p = argparse.ArgumentParser()
    p.add_argument('platform', choices=['windows','macos','android','all'])
    p.add_argument('--arch',choices=['all','arm64','amd64'],default='all')
    p.add_argument('--offline',action='store_true',help='Use Gradle offline caches')
    p.add_argument('--debug', action='store_true', help='Separate Android debug package, never overwrite the release')
    p.add_argument('--version-code', type=int, default=3, help='Android versionCode')
    p.add_argument('--version-name', default=VERSION, help='Android versionName')
    args = p.parse_args()
    DIST.mkdir(parents=True, exist_ok=True)
    platforms = ['windows','macos','android'] if args.platform == 'all' else [args.platform]
    for target in platforms:
        if target=='android':
            print(android(args))
            continue
        for arch in (['amd64','arm64'] if args.arch=='all' else [args.arch]):
            if target=='macos':
                print(mac(arch))
            else:
                f=DIST/f'CPA-Dock-Windows-{arch}.exe'
                compile_bin('windows',arch,f)
                print(f)
    shutil.copyfile(ROOT/'THIRD_PARTY.md',DIST/'THIRD_PARTY.md')
    shutil.copyfile(PKG/'使用说明.txt',DIST/'使用说明.txt')
    sums=[hashlib.sha256(f.read_bytes()).hexdigest()+'  '+f.name for f in sorted(DIST.iterdir())
          if f.name=='THIRD_PARTY.md' or (f.suffix.lower() in {'.exe','.zip','.apk'}
          and (args.debug or not f.name.endswith('-debug.apk')))]
    (DIST/'SHA256SUMS.txt').write_text('\n'.join(sums)+'\n',encoding='utf-8')


if __name__ == '__main__':
    main()
