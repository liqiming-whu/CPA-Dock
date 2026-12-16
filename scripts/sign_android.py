"""Sign an Android release with this user's provisioned CPA Dock key.

Windows only. Never generates a key, invokes a shell with a password, or
passes credentials to Gradle. This module uses just the Python standard library.
"""
from __future__ import annotations

import argparse
import ctypes as ct
from ctypes import wintypes as wt
import hashlib
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
PIN = ROOT / 'packaging/android-certificate.sha256'
ALIAS = 'cpa-dock-release'
PACKAGE = 'top.venuslee.cpadock'


def pinned():
    value = PIN.read_text(encoding='ascii').strip().lower()
    if not re.fullmatch('[0-9a-f]{64}', value):
        raise ValueError('Invalid public certificate pin')
    return value


def signing_dir():
    if os.name != 'nt' or not os.environ.get('LOCALAPPDATA'):
        raise RuntimeError('Release signing requires the provisioned Windows account. '
                           'For an independent development build, use --debug.')
    return Path(os.environ['LOCALAPPDATA']) / 'CPA-Dock' / 'signing'


def sdk_tools():
    sdk = os.environ.get('ANDROID_HOME') or os.environ.get('ANDROID_SDK_ROOT')
    if not sdk:
        raise RuntimeError('Set ANDROID_HOME or ANDROID_SDK_ROOT')
    tools = Path(sdk) / 'build-tools' / '35.0.0'
    if not (tools/'lib/apksigner.jar').is_file():
        raise RuntimeError('Install Android Build Tools 35.0.0')
    return tools


def jdk(tool):
    home = os.environ.get('JAVA_HOME')
    exe = (Path(home)/'bin'/f'{tool}.exe') if home else shutil.which(tool)
    if not exe or not Path(exe).is_file():
        raise RuntimeError('JDK tool missing: ' + tool)
    return str(exe)


def protected_password(data):
    class Blob(ct.Structure):
        _fields_ = [('size', wt.DWORD), ('data', ct.c_void_p)]
    src = ct.create_string_buffer(data)
    inp = Blob(len(data), ct.addressof(src))
    out = Blob()
    lib = ct.WinDLL('crypt32', use_last_error=True)
    kernel = ct.WinDLL('kernel32', use_last_error=True)
    kernel.LocalFree.argtypes = [ct.c_void_p]
    kernel.LocalFree.restype = ct.c_void_p
    if not lib.CryptUnprotectData(ct.byref(inp), None, None, None, None, 1, ct.byref(out)):
        raise RuntimeError('This Windows account cannot open the store. Restore from the private backup.')
    try:
        return ct.string_at(out.data, out.size)
    finally:
        ct.memset(out.data, 0, out.size)
        kernel.LocalFree(out.data)


def run(args, stdin=b''):
    proc = subprocess.run([str(a) for a in args], input=stdin, capture_output=True,
                          timeout=150, shell=False)
    if proc.returncode:
        raise RuntimeError(f'{Path(args[0]).name} returned {proc.returncode}. Check SDK and signing setup.')
    return proc.stdout


def check_store(directory=None):
    directory = directory or signing_dir()
    files = [directory / k for k in ('release.p12','release.dpapi','release.sha256')]
    if not all(f.is_file() and f.resolve() == f for f in files):
        raise RuntimeError('CPA Dock release signing files missing. Restore original key or use --debug.')
    store, protected, pin_file = files
    if pin_file.read_text(encoding='ascii').strip().lower() != pinned():
        raise RuntimeError('Wrong certificate pin. No build will be signed.')
    pw = protected_password(protected.read_bytes())
    if not re.fullmatch(rb'[a-zA-Z0-9_-]{38,128}', pw):
        raise RuntimeError('Invalid signing configuration')
    cert = run([jdk('keytool'),'-exportcert','-keystore',store,
                '-storetype','PKCS12','-alias',ALIAS],pw+b'\n')
    if hashlib.sha256(cert).hexdigest() != pinned():
        raise RuntimeError('Wrong certificate in release store. Stopping.')
    return store, pw


def inspect_apk(apk):
    sdk = sdk_tools()
    data = run([sdk/'aapt.exe','dump','badging',apk]).decode('utf-8',errors='replace')
    identity = re.search(r"^package: name='([^']+)' versionCode='([0-9]+)' versionName='([^']+)'",data,re.M)
    if not identity or identity[1] != PACKAGE or int(identity[2])<1:
        raise RuntimeError('Unexpected application id or version')
    if 'application-debuggable' in data:
        raise RuntimeError('Refusing a debuggable APK')
    with zipfile.ZipFile(apk) as z:
        if 'lib/arm64-v8a/libcpadock.so' not in z.namelist() or 'assets/runtime.zip' not in z.namelist():
            raise RuntimeError('Missing CPA Dock components')
    return int(identity[2]), identity[3]


def verify(apk):
    sdk = sdk_tools()
    code, name = inspect_apk(apk)
    run([sdk/'zipalign.exe','-c','-P','16','4',apk])
    data = run([jdk('java'),'-jar',sdk/'lib/apksigner.jar','verify',
                '--verbose','--print-certs',apk]).decode('utf-8',errors='replace')
    ids = re.findall(r'Signer #\d+ certificate SHA-256 digest:\s*([0-9a-fA-F]{64})',data)
    if [v.lower() for v in ids] != [pinned()] or not all(
        re.search(r'Verified using v'+i+r' scheme .*?: true',data) for i in ['2','3']):
        raise RuntimeError('Certificate pin or APK v2/v3 signature verification failed')
    return code, name


def sign(apk, dest, directory=None):
    apk, dest = Path(apk).resolve(), Path(dest).resolve()
    if apk == dest:
        raise ValueError('Input and output must differ')
    expected = inspect_apk(apk)
    store, password = check_store(directory)
    sdk = sdk_tools()
    dest.parent.mkdir(exist_ok=True,parents=True)
    with tempfile.TemporaryDirectory(prefix='dock-sign-',dir=dest.parent) as temp:
        temp = Path(temp)
        aligned = temp / 'aligned.apk'
        signed = temp / 'signed.apk'
        run([sdk/'zipalign.exe','-P','16','4',apk,aligned])
        run([jdk('java'),'-jar',sdk/'lib/apksigner.jar','sign',
             '--ks',store,'--ks-type','PKCS12','--ks-key-alias',ALIAS,'--ks-pass','stdin',
             '--v2-signing-enabled','true','--v3-signing-enabled','true',
             '--v4-signing-enabled','false','--out',signed,aligned],password+b'\n')
        if verify(signed) != expected:
            raise RuntimeError('Unexpected package metadata')
        os.replace(signed,dest)
    print(f'Verified release {PACKAGE} {expected[1]} ({expected[0]}) SHA-256 {pinned()}')
    return dest


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    options = parser.add_mutually_exclusive_group(required=True)
    options.add_argument('--check', action='store_true')
    options.add_argument('--verify',type=Path)
    args = parser.parse_args()
    if args.check:
        check_store()
        print('Release keystore verified. SHA-256',pinned())
    else:
        print('Verified release', PACKAGE, verify(args.verify), 'SHA-256',pinned())
