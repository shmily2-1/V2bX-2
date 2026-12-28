#!/usr/bin/env python3
"""End-to-end test: real V2bX binary, real Xboard-shaped loopback panel,
real yamabiko client (-init from the subscription URL), real SOCKS5 traffic.

Usage:
    python scripts/test-tsubasa-runtime.py V2bX-binary yamabiko-binary
    TSUBASA_E2E_MASQUERADE=quic python scripts/test-tsubasa-runtime.py ...   # also exercise look=quic + hello=browser
    TSUBASA_E2E_MASQUERADE=quic TSUBASA_E2E_SNI='' python scripts/test-tsubasa-runtime.py ...  # auto-selected site
"""
import base64
import copy
import json
import os
from pathlib import Path
import signal
import socket
import socketserver
import struct
import subprocess
import sys
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

CREDENTIAL = '7b5c9d21-1111-4222-8333-444455556666'


def wait_for(check, timeout=25):
    deadline = time.monotonic() + timeout
    last = None
    while time.monotonic() < deadline:
        try:
            if check():
                return
        except Exception as exc:
            last = exc
        time.sleep(0.2)
    raise AssertionError(f'condition timed out: {last}')


def socks5_exchange(socks_port, target_port, payload):
    with socket.create_connection(('127.0.0.1', socks_port), timeout=5) as s:
        s.settimeout(8)
        s.sendall(b'\x05\x01\x00')
        assert s.recv(2) == b'\x05\x00', 'socks5 auth negotiation failed'
        dest = b'\x05\x01\x00\x01' + socket.inet_aton('127.0.0.1') + struct.pack('!H', target_port)
        s.sendall(dest)
        head = s.recv(10)
        assert len(head) == 10 and head[1] == 0, f'socks5 connect failed: {head!r}'
        s.sendall(payload)
        got = b''
        while len(got) < len(payload):
            chunk = s.recv(len(payload) - len(got))
            if not chunk:
                break
            got += chunk
        assert got == payload, f'echo mismatch {len(got)}/{len(payload)}'


def main():
    if len(sys.argv) != 3:
        raise SystemExit('usage: test-tsubasa-runtime.py V2BIX YAMABIKO')
    v2bx_bin = Path(sys.argv[1]).resolve()
    yama_bin = Path(sys.argv[2]).resolve()
    with socket.socket() as probe:
        probe.bind(('127.0.0.1', 0))
        wire_port = probe.getsockname()[1]
    with socket.socket() as probe:
        probe.bind(('127.0.0.1', 0))
        socks_port = probe.getsockname()[1]

    class Echo(socketserver.BaseRequestHandler):
        def handle(self):
            self.request.settimeout(15)
            try:
                while True:
                    data = self.request.recv(65536)
                    if not data:
                        return
                    self.request.sendall(data)
            except OSError:
                return

    class EchoServer(socketserver.ThreadingTCPServer):
        allow_reuse_address = True
        daemon_threads = True

    echo = EchoServer(('127.0.0.1', 0), Echo)
    # Bind to a non-loopback local interface? The upstream client dials loopback targets
    # only through our server (server uses default net.Dialer via Config.Dial), which allows loopback.
    echo_addr = echo.server_address

    state = {'users': [{'id': 101, 'uuid': CREDENTIAL}], 'reports': [], 'sub_requests': 0}
    lock = threading.Lock()
    sub_token = 'test-sub-token'
    masquerade = os.environ.get('TSUBASA_E2E_MASQUERADE', 'none')
    sni = os.environ.get('TSUBASA_E2E_SNI', 'www.cloudflare.com' if masquerade == 'quic' else '')
    if masquerade == 'quic':
        query = ['look=quic', 'hello=browser']
        if sni:
            query.insert(1, 'sni=' + sni)
        link_query = '?' + '&'.join(query)
    else:
        link_query = ''

    class Panel(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def do_GET(self):
            path = self.path.split('?', 1)[0]
            with lock:
                if path == f'/s/{sub_token}':
                    state['sub_requests'] += 1
                    # Same base64 URI shape as app/Protocols/Tsubasa.php.
                    link = f'tsubasa://{CREDENTIAL}@127.0.0.1:{wire_port}{link_query}#Tsubasa-E2E\r\n'
                    body = base64.b64encode(link.encode())
                    self.send_response(200)
                    self.send_header('Content-Type', 'text/plain')
                    self.send_header('Content-Length', str(len(body)))
                    self.end_headers()
                    self.wfile.write(body)
                    return
                if path.endswith('/config'):
                    body = {'protocol': 'tsubasa', 'server_port': wire_port, 'transport': 'udp',
                            'masquerade': masquerade, 'sni': sni, 'look_target': '',
                            'fec': False, 'fec_target': 0.001,
                            'base_config': {'pull_interval': 1, 'push_interval': 1}}
                elif path.endswith('/user'):
                    body = {'users': copy.deepcopy(state['users'])}
                elif path.endswith('/alivelist'):
                    body = {'alive': {}}
                else:
                    self.send_error(404)
                    return
            raw = json.dumps(body).encode()
            self.send_response(200)
            self.send_header('Content-Type', 'application/json')
            self.end_headers()
            self.wfile.write(raw)

        def do_POST(self):
            length = int(self.headers.get('Content-Length') or 0)
            raw = self.rfile.read(length)
            with lock:
                if self.path.split('?', 1)[0].endswith('/push'):
                    state['reports'].append(json.loads(raw.decode()))
            self.send_response(200)
            self.send_header('Content-Type', 'application/json')
            self.end_headers()
            self.wfile.write(b'{"data":true}')

    panel = ThreadingHTTPServer(('127.0.0.1', 0), Panel)
    for server in (echo, panel):
        threading.Thread(target=server.serve_forever, daemon=True).start()

    processes = []
    with tempfile.TemporaryDirectory(prefix='tsubasa-e2e-') as temp:
        root = Path(temp)
        cfg_path = root / 'config.json'
        cfg = {'Log': {'Level': 'info'}, 'Cores': [{'Type': 'tsubasa'}], 'Nodes': [{
            'Core': 'tsubasa', 'Name': 'tsubasa-e2e',
            'ApiHost': f'http://127.0.0.1:{panel.server_port}',
            'ApiKey': 'e2e-token', 'NodeID': 501, 'NodeType': 'tsubasa',
            'ListenIP': '127.0.0.1', 'SendIP': '127.0.0.1',
            'CertConfig': {'CertMode': 'none'}}]}
        cfg_path.write_text(json.dumps(cfg), encoding='utf-8')
        log_path = root / 'v2bx.log'
        out = log_path.open('wb')
        # On Windows CTRL_BREAK_EVENT is broadcast to every process sharing
        # the console unless the child owns a new process group.
        flags = subprocess.CREATE_NEW_PROCESS_GROUP if os.name == 'nt' else 0
        v2bx = subprocess.Popen([str(v2bx_bin), 'server', '-c', str(cfg_path)],
                                stdout=out, stderr=subprocess.STDOUT, creationflags=flags)
        processes.append((v2bx, out))
        try:
            # Step 1: yamabiko imports the panel subscription URL itself via -init.
            yama_cfg = root / 'yamabiko.toml'
            sub_url = f'http://127.0.0.1:{panel.server_port}/s/{sub_token}'
            init = subprocess.run([str(yama_bin), '-init', '-config', str(yama_cfg), '-home', 'none'],
                                  input=sub_url.encode(), capture_output=True, timeout=60)
            assert init.returncode == 0, f'yamabiko -init failed: {init.stderr.decode(errors="replace")}'
            assert state['sub_requests'] == 1, f'panel subscription was not fetched: {state["sub_requests"]}'
            text = yama_cfg.read_text(encoding='utf-8')
            assert CREDENTIAL in text and f'127.0.0.1:{wire_port}' in text, f'imported config missing node: {text}'
            # Top-level proxy settings must precede every [table] the init wrote.
            yama_cfg.write_text(
                f'socks-listen = "127.0.0.1:{socks_port}"\nmode = "proxy"\n' + text,
                encoding='utf-8')
            yama_log = (root / 'yamabiko.log').open('wb')
            yama = subprocess.Popen([str(yama_bin), '-config', str(yama_cfg)],
                                    stdout=yama_log, stderr=subprocess.STDOUT, creationflags=flags)
            processes.append((yama, yama_log))

            payload = b'tsubasa-yamabiko-socks5-e2e;' * 256
            target_port = echo_addr[1]

            def roundtrip():
                try:
                    socks5_exchange(socks_port, target_port, payload)
                    return True
                except Exception:
                    return False

            try:
                wait_for(roundtrip, timeout=40)
            except AssertionError:
                raise AssertionError('proxy round trip failed\n--- v2bx log ---\n' + log_path.read_text(errors='replace')[-4000:]
                                     + '\n--- yamabiko log ---\n' + (root / 'yamabiko.log').read_text(errors='replace')[-4000:])
            print(f'PASS: yamabiko imported panel subscription and completed SOCKS5 TCP echo through V2bX (masquerade={masquerade})')

            # Step 2: traffic reaches the loopback panel through UniProxy /push.
            with lock:
                state['reports'].clear()
            wait_for(lambda: any(str(101) in r for r in state['reports']), timeout=20)
            print('PASS: per-user traffic reported to panel /push for UID 101')

            # Step 3: panel removes the user -> credential revoked on live node.
            with lock:
                state['users'] = []
            wait_for(lambda: not roundtrip(), timeout=20)
            print('PASS: panel revocation closed access for the user')
        finally:
            for proc, handle in reversed(processes):
                if proc.poll() is None:
                    try:
                        if os.name == 'nt':
                            proc.terminate()
                        else:
                            proc.send_signal(signal.SIGTERM)
                    except Exception:
                        pass
                    try:
                        proc.wait(timeout=8)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                handle.close()
    echo.shutdown()
    panel.shutdown()


if __name__ == '__main__':
    main()
