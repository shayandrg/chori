"""Exercise the actual socket-activated core without touching network routes."""
import json
import os
import socket
import sys
import time
import urllib.request

if os.geteuid() == 0:
    raise RuntimeError("Run as a regular desktop user")

for attempt in range(2):
    with socket.socket(socket.AF_UNIX) as control:
        control.settimeout(8)
        control.connect(sys.argv[1])
        with control.makefile("rb") as stream:
            line = stream.readline()
            assert line.startswith(b"CHORI_READY "), "No tunnel handshake"
            ready = json.loads(line.removeprefix(b"CHORI_READY "))
            req = urllib.request.Request(
                f"http://127.0.0.1:{ready['port']}/api/status",
                headers={"Authorization": "Bearer " + ready["token"]},
            )
            with urllib.request.urlopen(req, timeout=5) as response:
                assert json.load(response)["isElevated"]
            control.shutdown(socket.SHUT_WR)
            assert stream.read() == b""
    print(f"Session {attempt + 1} started with NET_ADMIN and stopped")
    time.sleep(0.5)
