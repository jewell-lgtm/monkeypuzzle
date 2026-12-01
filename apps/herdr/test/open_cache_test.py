"""Exercise the saved rows and asynchronous reload in a real fzf terminal."""
import errno
import fcntl
import json
import os
from pathlib import Path
import pty
import select
import struct
import tempfile
import termios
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

    def read_until(expected):
        output = b""
        deadline = time.monotonic() + 8
        while expected not in output and time.monotonic() < deadline:
            if select.select([terminal], [], [], 0.1)[0]:
                try:
                    output += os.read(terminal, 65536)
                except OSError as exc:
                    if exc.errno != errno.EIO:
                        raise
                    break
        assert expected in output, output[-1500:]

    try:
        fcntl.ioctl(terminal, termios.TIOCSWINSZ, struct.pack("HHHH", 30, 120, 0, 0))
        read_until(b"saved-piece")
        deadline = time.monotonic() + 5
        while not (tmp / "refreshing").exists() and time.monotonic() < deadline:
            time.sleep(0.05)
        assert (tmp / "refreshing").exists(), "picker did not start a fresh query"
        (tmp / "release").touch()
        read_until(b"fresh-piece")
        os.write(terminal, b"fresh-piece")
        read_until(b"1/2")
        os.write(terminal, b"\r")
        deadline = time.monotonic() + 5
        while not (tmp / "switched").exists() and time.monotonic() < deadline:
            time.sleep(0.05)
        assert (tmp / "switched").exists(), "fresh row did not reach mp switch"
    finally:
        (tmp / "release").touch()
        os.close(terminal)
        deadline = time.monotonic() + 2
        while time.monotonic() < deadline:
            if os.waitpid(pid, os.WNOHANG)[0] == pid:
                break
            time.sleep(0.05)
