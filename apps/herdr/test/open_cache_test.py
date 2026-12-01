"""Exercise the saved rows and asynchronous reload in a real fzf terminal.

A reader thread drains the terminal for the whole run: fzf blocks on a full
pty while its spinner redraws, and a blocked fzf never handles the keys sent
to it.
"""
import fcntl
import json
import os
from pathlib import Path
import pty
import select
import struct
import tempfile
import termios
import threading
import time

open_script = Path(__file__).resolve().parent.parent / "scripts" / "open.sh"
with tempfile.TemporaryDirectory() as tmp:
    tmp = Path(tmp)
    for state in ("saved", "fresh"):
        project = {
            "name": "demo", "path": str(tmp), "exists": True, "is_project": True,
            "pieces": [{"name": f"{state}-piece", "worktree_path": str(tmp)}],
        }
        (tmp / f"{state}.json").write_text(json.dumps({"projects": [project]}))
    mp = tmp / "mp"
    mp.write_text('''#!/bin/bash
set -eu
cd "$(dirname "$0")"
case "$*" in
    "go --pieces-only --cached") cat saved.json ;;
    "go --pieces-only")
        touch refreshing
        while [[ ! -e release ]]; do sleep 0.05; done
        cat fresh.json ;;
    "switch --project demo --piece fresh-piece") touch switched ;;
    *) exit 2 ;;
esac
''')
    mp.chmod(0o755)

    pid, terminal = pty.fork()
    if pid == 0:
        env = dict(os.environ, HERDR_ENV="1", MP_PLUGIN_BIN=str(mp), TERM="xterm-256color")
        env.pop("MP_PLUGIN_FILTER", None)
        env.pop("FZF_DEFAULT_OPTS", None)
        env.pop("FZF_DEFAULT_OPTS_FILE", None)
        os.execvpe("bash", ["bash", str(open_script)], env)

    screen = bytearray()
    screen_lock = threading.Lock()
    finished = threading.Event()

    def drain():
        while not finished.is_set():
            if not select.select([terminal], [], [], 0.05)[0]:
                continue
            try:
                chunk = os.read(terminal, 65536)
            except OSError:
                return
            with screen_lock:
                screen.extend(chunk)
            # Answer cursor-position queries as a terminal would.
            for _ in range(chunk.count(b"\x1b[6n")):
                os.write(terminal, b"\x1b[1;1R")

    def shown_since(mark, expected):
        with screen_lock:
            return expected in screen[mark:]

    def screen_mark():
        with screen_lock:
            return len(screen)

    def wait_for(condition, description, seconds=8):
        deadline = time.monotonic() + seconds
        while not condition() and time.monotonic() < deadline:
            time.sleep(0.02)
        if not condition():
            with screen_lock:
                tail = bytes(screen[-1500:])
            raise AssertionError(f"{description}: {tail!r}")

    threading.Thread(target=drain, daemon=True).start()
    try:
        fcntl.ioctl(terminal, termios.TIOCSWINSZ, struct.pack("HHHH", 30, 120, 0, 0))
        wait_for(lambda: shown_since(0, b"saved-piece"), "saved rows were not shown")
        wait_for(lambda: (tmp / "refreshing").exists(), "picker did not start a fresh query")
        # A filter typed while the refresh runs matches the refreshed rows.
        mark = screen_mark()
        os.write(terminal, b"fresh-piece")
        wait_for(lambda: shown_since(mark, b"0/2"), "filter was not applied to the saved rows")
        mark = screen_mark()
        (tmp / "release").touch()
        wait_for(lambda: shown_since(mark, b"1/2"), "refreshed rows did not keep the filter")
        os.write(terminal, b"\r")
        wait_for(lambda: (tmp / "switched").exists(), "fresh row did not reach mp switch", 5)
    finally:
        finished.set()
        (tmp / "release").touch()
        os.close(terminal)
        deadline = time.monotonic() + 2
        while time.monotonic() < deadline:
            if os.waitpid(pid, os.WNOHANG)[0] == pid:
                break
            time.sleep(0.05)
