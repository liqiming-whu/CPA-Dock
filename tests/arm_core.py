"""Run just the Linux ARM64 payload with the APK's userland under qemu-user."""
import hashlib
import io
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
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
    work = Path(scratch)
    with zipfile.ZipFile(apk) as z:
        runtime = zipfile.ZipFile(io.BytesIO(z.read('assets/runtime.zip')))
        for label in runtime.namelist():
            if label.startswith('rootfs/lib/') and '..' not in label.split('/'):
                runtime.extract(label, work)
    root = work/'rootfs'
    with tarfile.open(next(cache.glob('CLIProxyAPI_*_linux_aarch64.tar.gz'))) as t:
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
    (work/'config.yaml').write_text(
        f'config-version: 8\nserver:\n  host: "127.0.0.1"\n  port: {port}\n'
        f'management:\n  allow-remote: false\n  secret-key: "{key}"\n  disable-auto-update-panel: true\n'
        f'access:\n  api-keys: ["{secrets.token_hex(22)}"]\noauth:\n  auth-dir: "./oauth"\n',
        encoding='utf-8')
    base = f'http://127.0.0.1:{port}'
    local = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with (work/'output.txt').open('wb') as out:
        p = subprocess.Popen([emu,'-L',root,'-E','LD_LIBRARY_PATH=/lib/aarch64-linux-gnu',
                              exe,'-config','config.yaml','-local-model'],cwd=work,
                             env=dict(PATH='/bin:/usr/bin',HOME=str(work)),stdout=out,stderr=out)
        try:
            end=time.monotonic()+70
            while time.monotonic()<end:
                if p.poll() is not None:
                    error=(work/'output.txt').read_text(errors='replace').replace(key,'(redacted)')
                    for line in error.splitlines():
                        if any(w in line for w in ['error while loading','GLIBC_', 'qemu:', 'shared object file']):print(line[:200])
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
            print('PASS Linux ARM64 core + Android runtime glibc: health, panel, SIWC route, management')
        finally:
            if p.poll() is None:
                p.terminate()
                try: p.wait(timeout=8)
                except subprocess.TimeoutExpired:
                    p.kill()
                    p.wait()
