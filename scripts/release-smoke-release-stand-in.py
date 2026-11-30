#!/usr/bin/env python3
"""Local stand-in for the release server, for release-smoke.sh only.

An HTTPS proxy on loopback, given to the smoke's own test daemon through
HTTPS_PROXY. A CONNECT to api.github.com is answered here, with the test
certificate: GET /repos/dmz006/datawatch/releases returns one release, any
other path 404. A CONNECT to any other host is tunnelled to that host
unchanged, so the daemon's other outbound calls behave as without the proxy.

usage: release-smoke-release-stand-in.py CERT KEY PORT REQUEST_LOG

It ends by itself when the process that started it is gone.
"""
import json
import os
import select
import socket
import ssl
import sys
import threading
import time

HOST = "api.github.com"
PATH = "/repos/dmz006/datawatch/releases"
# Never newer than a real build, so nothing is ever offered for install.
TAG = "v0.0.1"


def read_head(conn):
    head = b""
    while b"\r\n\r\n" not in head:
        part = conn.recv(4096)
        if not part or len(head) > 65536:
            raise OSError("no request")
        head += part
    return head


def answer(conn, context, log):
    tls = context.wrap_socket(conn, server_side=True)
    line = read_head(tls).split(b"\r\n", 1)[0].decode("latin-1")
    with open(log, "a", encoding="utf-8") as out:
        out.write(line + "\n")
    words = line.split()
    if len(words) > 1 and words[0] == "GET" and words[1].split("?")[0] == PATH:
        status, body = "200 OK", json.dumps([{"tag_name": TAG}]).encode()
    else:
        status, body = "404 Not Found", b'{"message":"Not Found"}'
    tls.sendall(("HTTP/1.1 %s\r\nContent-Type: application/json\r\n"
                 "Connection: close\r\nContent-Length: %d\r\n\r\n"
                 % (status, len(body))).encode() + body)
    tls.close()


def tunnel(conn, host, port):
    try:
        upstream = socket.create_connection((host, port), timeout=15)
    except OSError:
        conn.sendall(b"HTTP/1.1 502 Bad Gateway\r\n\r\n")
        return
    with upstream:
        conn.sendall(b"HTTP/1.1 200 Connection established\r\n\r\n")
        peers = {conn: upstream, upstream: conn}
        while True:
            ready, _, _ = select.select(list(peers), [], [], 300)
            if not ready:
                return
            for src in ready:
                data = src.recv(65536)
                if not data:
                    return
                peers[src].sendall(data)


def serve(conn, context, log):
    try:
        words = read_head(conn).split(b"\r\n", 1)[0].decode("latin-1").split()
        if len(words) < 2 or words[0] != "CONNECT":
            conn.sendall(b"HTTP/1.1 405 Method Not Allowed\r\n\r\n")
            return
        host, _, port = words[1].rpartition(":")
        if host == HOST and port == "443":
            conn.sendall(b"HTTP/1.1 200 Connection established\r\n\r\n")
            answer(conn, context, log)
        else:
            tunnel(conn, host.strip("[]"), int(port))
    except (OSError, ValueError):
        pass
    finally:
        conn.close()


def end_with_parent(parent):
    while os.getppid() == parent:
        time.sleep(2)
    os._exit(0)


def main():
    cert, key, port, log = sys.argv[1], sys.argv[2], int(sys.argv[3]), sys.argv[4]
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(cert, key)
    threading.Thread(target=end_with_parent, args=(os.getppid(),), daemon=True).start()
    listener = socket.socket()
    listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    listener.bind(("127.0.0.1", port))
    listener.listen()
    while True:
        conn, _ = listener.accept()
        threading.Thread(target=serve, args=(conn, context, log), daemon=True).start()


if __name__ == "__main__":
    main()
