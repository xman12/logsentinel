"""Run after make build-macos. No real data, Keychain entries or integrations."""
import base64
import json
import os
from pathlib import Path
import platform
import shutil
import socket
import subprocess
import tempfile
import time
from urllib.request import build_opener, ProxyHandler, Request
from urllib.error import HTTPError

bundle = Path('dist/LogSentinel.app').resolve()
helper = bundle/'Contents/Helpers/logsentinel'
http = build_opener(ProxyHandler({}))

with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    env = {k:v for k,v in os.environ.items() if not k.startswith('LOGSENTINEL_')}
    env['LOGSENTINEL_DATA_DIR'] = str(root/'server')
    with socket.socket() as sock:
        sock.bind(('127.0.0.1',0))
        env['LOGSENTINEL_ADDR'] = '%s:%d' % sock.getsockname()
    p = subprocess.Popen([helper],env=env)
    try:
        for i in range(60):
            try:
                assert json.load(http.open('http://'+env['LOGSENTINEL_ADDR']+'/api/health',timeout=2))['status']=='ok'
                break
            except OSError:
                time.sleep(.1)
        else:
            raise RuntimeError('server not ready')
    finally:
        p.terminate()
        assert p.wait(12)==0
    subprocess.run(['bash','desktop/macos/import.sh',env['LOGSENTINEL_DATA_DIR']],env=dict(env,HOME=tmp),check=True)
    env['LOGSENTINEL_DATA_DIR'] = str(root/'private')
    env['LOGSENTINEL_SESSION_KEY_PIPE']='1'
    p = subprocess.Popen([helper,'--desktop'],env=env,stdin=subprocess.PIPE,stdout=subprocess.PIPE)
    try:
        p.stdin.write(base64.b64encode(os.urandom(32))+b'\n')
        p.stdin.flush()
        ready = json.loads(p.stdout.readline())
        assert ready['host'].startswith('127.0.0.1:')
        assert json.loads(p.stdout.readline())['Actions']==0
        url='http://'+ready['host']
        try:
            http.open(url+'/api/projects',timeout=3)
            raise AssertionError('missing authentication')
        except HTTPError as e:
            assert e.code==403
        for path in ['/','/api/projects','/api/health']:
            req=Request(url+path,headers={'Cookie':'ls_session='+ready['token']})
            assert http.open(req,timeout=3).status==200
        for cmd in ['pause','resume','scan','wake']:
            p.stdin.write((cmd+'\n').encode())
            p.stdin.flush()
            assert json.loads(p.stdout.readline())['Active']==0
    finally:
        p.stdin.close()
        assert p.wait(12)==0
    print('Server, import, desktop protocol and EOF shutdown OK',flush=True)

    # Build an isolated UI harness to exercise the real WKWebView and its cookie store.
    app = root/'Smoke.app'
    shutil.copytree(bundle,app)
    plist=app/'Contents/Info.plist'
    plist.write_text(plist.read_text().replace('local.logsentinel.desktop','local.logsentinel.smoke'))
    src=Path('desktop/macos/main.swift').read_text()
    src=src.replace('FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Library/Application Support/LogSentinel")','URL(fileURLWithPath:ProcessInfo.processInfo.environment["LOGSENTINEL_DATA_DIR"]!)')
    src=src.replace('try DesktopKey.load(directory:support)','"smoke"')
    src=src.replace('application.run()', '''
DispatchQueue.main.asyncAfter(deadline:.now()+6) {
    guard delegate.loaded,delegate.snapshot != nil,let web = delegate.view else {exit(2)}
    web.evaluateJavaScript("document.body.innerText.includes('Инциденты')") { value,error in
        guard value as? Bool == true else {exit(3)}
        delegate.window.performClose(nil)
        guard !delegate.window.isVisible,delegate.child?.isRunning == true else {exit(4)}
        delegate.show()
        guard delegate.window.isVisible else {exit(5)}
        NSApp.terminate(nil)
    }
}
application.run()
''')
    source=root/'main.swift'
    source.write_text(src)
    executable=app/'Contents/MacOS/LogSentinel'
    subprocess.run(['swiftc','-target',platform.machine()+'-apple-macos13.0',source,'-o',executable],check=True)
    subprocess.run(['codesign','--force','--sign','-',app],check=True)
    env['LOGSENTINEL_DATA_DIR']=str(root/'ui')
    subprocess.run([executable],env=env,timeout=25,check=True)
    print('WKWebView, hide, reopen and quit OK')
