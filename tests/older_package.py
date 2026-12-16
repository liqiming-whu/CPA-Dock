"""Build an isolated Windows x64 update fixture without editing release-lock.json."""
from pathlib import Path
import json
import subprocess
import os
import sys
import hashlib
import urllib.request

project = Path(__file__).resolve().parents[1]
cache = project/'build/cache'
out = project/'build/payload'
out.mkdir(parents=True,exist_ok=True)
cache.mkdir(parents=True,exist_ok=True)
manifest = {}
for kind, repo, tag, name, expected in [
    ('core','CLIProxyAPI','v8.1.27','CLIProxyAPI_8.1.27_windows_amd64.zip',
     '231194088689626e8623e4519cfda6a434a969f900e1b5205a67a6d86661bd42'),
    ('panel','Cli-Proxy-API-Management-Center','v1.29.7','management.html',
     'e10a731639f1beca6c85d5bca84fe3f97f9b239a386218c48583f20d729113ed')
]:
    f=cache/(tag+'-'+name)
    if f.is_file():
        content=f.read_bytes()
    else:
        with urllib.request.urlopen(f'https://github.com/router-for-me/{repo}/releases/download/{tag}/{name}',timeout=120) as response:
            content=response.read(180*1024*1024)
    if hashlib.sha256(content).hexdigest()!=expected:
        sys.exit('Fixture checksum mismatch: '+name)
    if not f.exists():
        f.write_bytes(content)
    manifest[kind]=dict(version=tag,name=name,size=len(content),sha256=expected)
    (out/(kind+'.bin')).write_bytes(content)
(out/'manifest.json').write_text(json.dumps(manifest),encoding='utf-8')
subprocess.run(['go','build','-tags','shipped','-trimpath','-buildvcs=false','-o','build/dock-old.exe','.'],
               env=dict(os.environ,GOOS='windows',GOARCH='amd64',CGO_ENABLED='0'),check=True,cwd=project)
