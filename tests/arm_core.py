"""Run just the Linux ARM64 payload with the APK's userland under qemu-user."""
import hashlib
import io
import json
import os
from pathlib import Path
import secrets
import signal
import socket
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.request
import zipfile

project = Path(__file__).resolve().parents[1]
emu = os.environ.get('QEMU_AARCH64', 'qemu-aarch64')
apk = project/'dist/CPA-Dock-Android-arm64.apk'
cache = project/'build/cache'
with tempfile.TemporaryDirectory(prefix='dock-arm-') as scratch:
    work = Path(scratch)/'instance'
    work.mkdir()
    with zipfile.ZipFile(apk) as z:
        runtime = zipfile.ZipFile(io.BytesIO(z.read('assets/runtime.zip')))
        for label in runtime.namelist():
            if label.startswith('rootfs/') and '..' not in label.split('/'):
                runtime.extract(label, scratch)
        dock=z.read('lib/arm64-v8a/libcpadock.so')
    root = Path(scratch)/'rootfs'
    lock=json.loads((project/'packaging/release-lock.json').read_text(encoding='utf-8'))
    name, = [n for n in lock if n.endswith('_linux_aarch64.tar.gz')]
    archive=(cache/name).read_bytes()
    assert hashlib.sha256(archive).hexdigest()==lock[name]['sha256'] and archive in dock
    with tarfile.open(fileobj=io.BytesIO(archive)) as t:
        exe = work/'cli-proxy-api'
        exe.write_bytes(t.extractfile('cli-proxy-api').read())
        exe.chmod(0o700)
    panel = (cache/'management.html').read_bytes()
    (work/'static').mkdir()
    (work/'static/management.html').write_bytes(panel)
    key = secrets.token_hex(24)
    with socket.socket() as s:
        s.bind(('127.0.0.1',0))
        port = s.getsockname()[1]
    probe='--probe' in sys.argv
    (work/'plugins').mkdir()
    plugin_config='plugins:\n  enabled: true\n  dir: "./plugins"\n'
    if probe:
        (work/'plugins/dock-probe.so').write_bytes((project/'build/dock-probe.so').read_bytes())
        plugin_config+='  configs:\n    dock-probe:\n      enabled: true\n'
    (work/'config.yaml').write_text(
        f'config-version: 8\nserver:\n  host: "127.0.0.1"\n  port: {port}\n'
        f'management:\n  allow-remote: false\n  secret-key: "{key}"\n  disable-auto-update-panel: true\n'
        f'access:\n  api-keys: ["{secrets.token_hex(22)}"]\noauth:\n  auth-dir: "./oauth"\n'+plugin_config,
        encoding='utf-8')
    base = f'http://127.0.0.1:{port}'
    local = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    env=dict(PATH='/bin:/usr/bin',HOME=str(work),TMPDIR=str(work))
    command=[emu,'-L',root,'-E','LD_LIBRARY_PATH=/lib/aarch64-linux-gnu',exe]
    # Native plugins re-exec the ARM64 binary for a preflight check. Let
    # PRoot dispatch child processes through QEMU without system binfmt changes.
    if os.environ.get('PROOT'):
        for folder in ('tmp','dev','proc','sys','opt/cpa'):
            (root/folder).mkdir(exist_ok=True,parents=True)
        env.update(HOME='/opt/cpa',TMPDIR='/tmp',PROOT_NO_SECCOMP='1',
                   LD_LIBRARY_PATH=os.environ.get('LD_LIBRARY_PATH',''))
        command=[os.environ['PROOT'],'-q',emu,'-0','-r',root,'-b','/dev','-b','/proc','-b','/sys',
                 '-b',str(work)+':/opt/cpa','-w','/opt/cpa','/opt/cpa/cli-proxy-api']
    with (work/'output.txt').open('wb') as out:
        p = subprocess.Popen(command+['-config','config.yaml','-local-model'],cwd=work,
                             env=env,stdout=out,stderr=out,start_new_session=True)
        try:
            end=time.monotonic()+70
            while time.monotonic()<end:
                if p.poll() is not None:
                    error=(work/'output.txt').read_text(errors='replace').replace(key,'(redacted)')
                    for line in error.splitlines():
                        if any(w in line for w in ['error while loading','GLIBC_', 'qemu', 'shared object file', 'proot ', 'error:', 'fatal', 'panic']):print(line[:200])
                    raise RuntimeError('ARM64 core exited before health check')
                try:
                    with local.open(base+'/healthz',timeout=2) as r:
                        if json.load(r)['status']=='ok':break
                except OSError: time.sleep(.3)
            else: raise RuntimeError('ARM64 timeout')
            with local.open(base+'/management.html',timeout=10) as r:
                content=r.read()
                assert hashlib.sha256(content).digest()==hashlib.sha256(panel).digest()
                assert b'/oauth/siwc/bind' in content
            req=urllib.request.Request(base+'/v8/management/credentials',headers={'Authorization':'Bearer '+key})
            with local.open(req,timeout=10) as r: assert r.status==200
            req=urllib.request.Request(base+'/v8/management/plugins',headers={'Authorization':'Bearer '+key})
            with local.open(req,timeout=12) as r: plugins=json.load(r)
            assert plugins['plugins_enabled'] is True
            if probe:
                entry,=plugins['plugins']
                if not entry.get('effective_enabled'):
                    for line in (work/'output.txt').read_text(errors='replace').splitlines():
                        if 'pluginhost:' in line:
                            print(line.replace(key,'(redacted)')[:380])
                assert entry['id']=='dock-probe' and entry['registered'] and entry['effective_enabled']
                print('PASS Linux ARM64 .so registered and effective')
            print('PASS Linux ARM64',lock[name]['version'],'+ APK glibc: health, panel, SIWC route, management, plugins')
        finally:
            if p.poll() is None:
                os.killpg(p.pid,signal.SIGTERM)
                try: p.wait(timeout=8)
                except subprocess.TimeoutExpired:
                    os.killpg(p.pid,signal.SIGKILL)
                    p.wait()
