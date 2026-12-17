"""Upgrade a disposable v0.1.0 Windows profile without touching any other instance."""
from contextlib import contextmanager
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import urllib.request

project = Path(__file__).resolve().parents[1]
legacy = Path(sys.argv[1]).resolve()
current = project/'dist/CPA-Dock-Windows-amd64.exe'
assert hashlib.sha256(legacy.read_bytes()).hexdigest() == '393e2d4e6b13142ce96f41fcb480be68a5f9957f7bba759b086695d278b22fc3'
http = urllib.request.build_opener(urllib.request.ProxyHandler({}))


@contextmanager
def instance(exe, work):
    proc = subprocess.Popen([exe, '--data', work, '--no-open'], creationflags=subprocess.CREATE_NO_WINDOW)
    session = work/'session.url'

    def rpc(action=''):
        data = json.dumps({'action': action}).encode() if action else None
        headers = {'Origin': origin, 'X-Dock-Session': token, 'Content-Type': 'application/json'}
        req = urllib.request.Request(origin+('/action' if action else '/status'), data, headers)
        with http.open(req, timeout=6) as r:
            return json.load(r)

    def ready(action=''):
        if action:
            rpc(action)
        for _ in range(200):
            s = rpc()
            if not s['busy']:
                assert not s['error'] and s['running']
                return s
            time.sleep(.2)
        raise TimeoutError(action)

    try:
        for _ in range(100):
            if session.exists():
                break
            time.sleep(.1)
        origin, token = session.read_text().strip().split('/#')
        assert origin.startswith('http://127.0.0.1:')
        try:
            yield ready, rpc
        finally:
            rpc('quit')
            assert proc.wait(timeout=12) == 0 and not session.exists()
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait()


for populated in (False, True):
    with tempfile.TemporaryDirectory(dir=project/'build', prefix='legacy-dock-') as scratch:
        data = Path(scratch)
        home = data/'instance'
        with instance(legacy, data) as (ready, rpc):
            old = ready()
            assert old['core'] == 'v8.1.28'
            key, password = rpc('api-key'), rpc('admin-key')
        placeholder = home/'oauth/test-marker.txt'
        placeholder.write_text('keep')
        if populated:
            (home/'plugins/test-marker.txt').write_text('existing')
        with instance(current, data) as (ready, rpc):
            new = ready()
            assert new['core'] == 'v8.1.29' and new['previous'].startswith(old['core'])
            assert new['pluginsEnabled'] is not populated
            assert rpc('api-key') == key and rpc('admin-key') == password and old['port'] == new['port']
            assert ready('plugins-off')['pluginsEnabled'] is False
            assert ready('rollback')['core'] == old['core']
        with instance(current, data) as (ready, rpc):
            again = ready()
            assert again['core'] == old['core'] and again['pluginsEnabled'] is False
            assert ready('restore')['core'] == new['core']
            assert ready('plugins-on')['pluginsEnabled'] is True
            assert placeholder.read_text() == 'keep' and rpc('api-key') == key
        print('PASS 0.1.0 upgrade,', 'populated' if populated else 'empty', 'plugins, preferences, rollback, restore')
