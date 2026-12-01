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
import shlex
import struct
import sys
import tempfile
import termios
import threading
import time

mode = sys.argv[1] if len(sys.argv) > 1 else "filter"
track = mode in ("track", "retype")
open_script = Path(__file__).resolve().parent.parent / "scripts" / "open.sh"
with tempfile.TemporaryDirectory() as tmp:
    tmp = Path(tmp)
    for state, names in (("saved", ["tracked-piece", "saved-piece"]),
                         ("fresh", ["fresh-piece", "tracked-piece"])):
        project = {
            "name": "demo", "path": str(tmp), "exists": True, "is_project": True,
            "pieces": [{"name": name, "worktree_path": str(tmp)} for name in names],
        }
        (tmp / f"{state}.json").write_text(json.dumps({"projects": [project]}))
    mp = tmp / "mp"
    mp.write_text('''#!/bin/bash
set -eu
cd "$(dirname "$0")"
case "$*" in
    "go --pieces-only --cached")
        if [[ -e refreshed ]]; then cat fresh.json; else cat saved.json; fi ;;
    "go --pieces-only")
        touch refreshing
        while [[ ! -e release ]]; do sleep 0.05; done
        touch refreshed
        cat fresh.json ;;
    "switch --project demo --piece fresh-piece"|"switch --project demo --piece tracked-piece")
        printf '%s\n' "$5" > switched ;;
    *) exit 2 ;;
esac
''')
    mp.chmod(0o755)

    pid, terminal = pty.fork()
    if pid == 0:
        env = dict(os.environ, HERDR_ENV="1", MP_PLUGIN_BIN=str(mp), TERM="xterm-256color")
        env.pop("MP_PLUGIN_FILTER", None)
        if track:
            focus = shlex.quote(str(tmp / "focus"))
            env["FZF_DEFAULT_OPTS"] = f"--bind 'focus:execute-silent(echo {{3}} > {focus})'"
        else:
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
        if track:
            # Select a piece while the slow query runs, then move it to a
            # different list position in the fresh snapshot.
            focus = tmp / "focus"
            os.write(terminal, b"\x1b[A")
            wait_for(lambda: focus.exists() and focus.read_text().strip() == "tracked-piece",
                     "the tracked piece could not be highlighted before the reload")
            mark = screen_mark()
            (tmp / "release").touch()
            wait_for(lambda: shown_since(mark, b"fresh-piece"), "picker did not display refreshed rows")
            expected_piece = "tracked-piece"
            if mode == "retype":
                # Tracking ends with the reload, so a filter typed afterwards
                # ranks the list as usual. fzf marks tracking with +T or +t
                # on its info line.
                mark = screen_mark()
                os.write(terminal, b"piece")
                wait_for(lambda: shown_since(mark, b"2/3"), "filter was not applied to the refreshed rows")
                time.sleep(0.3)
                with screen_lock:
                    shown = bytes(screen[mark:])
                assert b"+T" not in shown and b"+t" not in shown, "tracking outlived the reload"
                expected_piece = focus.read_text().strip()
        else:
            # A filter typed while the refresh runs matches the refreshed rows.
            mark = screen_mark()
            os.write(terminal, b"fresh-piece")
            wait_for(lambda: shown_since(mark, b"0/3"), "filter was not applied to the saved rows")
            mark = screen_mark()
            (tmp / "release").touch()
            wait_for(lambda: shown_since(mark, b"1/3"), "refreshed rows did not keep the filter")
            time.sleep(0.3)
            with screen_lock:
                shown = bytes(screen[mark:])
            assert b"+T" not in shown and b"+t" not in shown, "reload left tracking on"
            expected_piece = "fresh-piece"
        os.write(terminal, b"\r")
        result = tmp / "switched"
        wait_for(lambda: result.exists() and result.read_text().strip() != "",
                 "fresh row did not reach mp switch")
        assert result.read_text().strip() == expected_piece, result.read_text()
    finally:
        finished.set()
        (tmp / "release").touch()
        os.close(terminal)
        deadline = time.monotonic() + 2
        while time.monotonic() < deadline:
            if os.waitpid(pid, os.WNOHANG)[0] == pid:
                break
            time.sleep(0.05)
