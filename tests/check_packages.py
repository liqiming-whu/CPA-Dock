"""Verify output checksums, bundled UI, per-platform binary types and runtime files."""
from pathlib import Path
from zipfile import ZipFile
from io import BytesIO
from hashlib import sha256
import plistlib
import struct
import json
import tarfile

root=Path(__file__).resolve().parents[1]
dist=root/'dist'
assets=root/'build/cache'
manifest=json.loads((root/'packaging/release-lock.json').read_text(encoding='utf-8'))
for name,meta in manifest.items():
    assert sha256((assets/name).read_bytes()).hexdigest()==meta['sha256'],name
panel=(assets/'management.html').read_bytes()
assert b'/oauth/siwc/bind' in panel and b'siwc_bind_supported' in panel
sums={line.split('  ')[1]:line.split('  ')[0] for line in (dist/'SHA256SUMS.txt').read_text().splitlines()}
assert len(sums)>=5
for name,s in sums.items():
    assert sha256((dist/name).read_bytes()).hexdigest()==s,name

def package(platform,arch):
    system='linux' if platform=='android' else platform
    variant='aarch64' if arch=='arm64' else 'amd64'
    tail='zip' if system=='windows' else 'tar.gz'
    candidate,=[k for k in manifest if k.endswith(f'_{system}_{variant}.{tail}')]
    return (assets/candidate).read_bytes()

def payload(boot,archive):
    assert panel in boot, 'expected exact standalone management.html'
    assert archive in boot, 'missing pinned core package'
    assert b'CPA Dock' in boot
    assert b'X-Dock-Session' in boot
    assert b'id="plugin-toggle"' in boot and b'id="plugins"' in boot
    assert b'/android/background' in boot
    assert b'dock-probe' not in boot

def test_pe(data,arm):
    assert data[:2]==b'MZ'
    offset,=struct.unpack_from('<I',data,60)
    assert data[offset:offset+4]==b'PE\0\0'
    machine,=struct.unpack_from('<H',data,offset+4)
    assert machine==(0xaa64 if arm else 0x8664)
    return struct.unpack_from('<H',data,offset+24+68)[0]

def test_mach(data,arm):
    magic,cpu=struct.unpack_from('<II',data,0)
    assert magic==0xfeedfacf
    assert cpu==(0x0100000c if arm else 0x01000007)
    assert struct.unpack_from('<I',data,12)[0]==2
    commands,=struct.unpack_from('<I',data,16)
    pos=32
    signed=False
    for _ in range(commands):
        t,n=struct.unpack_from('<II',data,pos)
        if t==0x1d:signed=True
        pos+=n
    if arm:assert signed,'ARM64 Mach-O missing LC_CODE_SIGNATURE'

def test_elf(b):
    assert b[:6]==b'\x7fELF\x02\x01'
    assert struct.unpack_from('<H',b,18)[0]==183

for arch in ('amd64','arm64'):
    arm=arch=='arm64'
    exe=(dist/f'CPA-Dock-Windows-{arch}.exe').read_bytes()
    assert test_pe(exe,arm)==2
    archive=package('windows',arch)
    payload(exe,archive)
    with ZipFile(BytesIO(archive)) as z:
        test_pe(z.read('cli-proxy-api.exe'),arm)
    print('Windows',arch,'OK')
    with ZipFile(dist/f'CPA-Dock-macOS-{arch}.zip') as z:
        assert z.testzip() is None
        pre='CPA Dock.app/Contents/'
        info=plistlib.loads(z.read(pre+'Info.plist'))
        assert info['CFBundleShortVersionString']=='0.2.0' and info['CFBundleVersion']=='2'
        exe=pre+'MacOS/'+info['CFBundleExecutable']
        assert (z.getinfo(exe).external_attr>>16)&0o111
        assert z.read(pre+'Resources/app.icns').startswith(b'icns')
        app=z.read(exe)
        archive=package('darwin',arch)
        payload(app,archive)
        test_mach(app,arm)
        with tarfile.open(fileobj=BytesIO(archive)) as core:
            test_mach(core.extractfile('cli-proxy-api').read(),arm)
    print('macOS',arch,'OK')
android_name = 'CPA-Dock-Android-arm64.apk'
if not (dist/android_name).exists():
    android_name = 'CPA-Dock-Android-arm64-debug.apk'
with ZipFile(dist/android_name) as z:
    assert z.testzip() is None
    assert sum(i.compress_size for i in z.infolist())>0.9*(dist/android_name).stat().st_size
    for notice in (root/'licenses').glob('*.txt'):
        assert z.read('assets/licenses/'+notice.name)==notice.read_bytes()
    assert 'classes.dex' in z.namelist()
    dex=z.read('classes.dex')
    assert b'BackgroundSettings' in dex and b'android.settings.REQUEST_IGNORE_BATTERY_OPTIMIZATIONS' in dex
    assert not any(b in dex for b in (b'robolectric', b'BackgroundTest', b'dock-probe'))
    assert all('dock-probe' not in name for name in z.namelist())
    for lib in ('libcpadock.so','libproot.so','libproot_loader.so'):
        test_elf(z.read('lib/arm64-v8a/'+lib))
    app=z.read('lib/arm64-v8a/libcpadock.so')
    assert b'/system/bin/linker64' in app
    payload(app,package('android','arm64'))
    with ZipFile(BytesIO(z.read('assets/runtime.zip'))) as fs:
        for p in ['lib/libtalloc.so.2','lib/libandroid-shmem.so','rootfs/lib/ld-linux-aarch64.so.1','rootfs/lib/aarch64-linux-gnu/libc.so.6']:
            test_elf(fs.read(p))
        assert b'BEGIN CERTIFICATE' in fs.read('rootfs/etc/ssl/certs/ca-certificates.crt')
        assert not any(e.startswith('/') or '..' in e.split('/') for e in fs.namelist())
    assert not any('.yaml' in k or 'injected.js' in k for k in z.namelist())
print('Android ARM64 OK')
