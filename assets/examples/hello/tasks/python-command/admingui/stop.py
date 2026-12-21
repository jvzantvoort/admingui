"""Stopping a run: admingui sends SIGTERM, which raises Stopped in the main thread.

A Stop that arrives while the main thread writes a log line or the status is held back
until the write is done, so that neither is left half-written and a stage never stays
RUNNING because Stopped was raised just after it started.
"""

import contextlib
import signal
import threading

EXIT_STATUS = 143  # 128 + SIGTERM, as for a shell script that is stopped

_held = threading.local()
_pending = False


class Stopped(SystemExit):
    """Raised in the main thread when admingui stops the run."""

    def __init__(self):
        super().__init__(EXIT_STATUS)


def _depth():
    return getattr(_held, "depth", 0)


def _on_term(signum, frame):
    global _pending
    if _depth():
        _pending = True
        return
    raise Stopped()


def install():
    """Makes SIGTERM raise Stopped. Does nothing outside the main thread."""
    if threading.current_thread() is threading.main_thread():
        signal.signal(signal.SIGTERM, _on_term)


@contextlib.contextmanager
def held():
    """Holds back Stopped until the block is done, then raises it."""
    global _pending
    _held.depth = _depth() + 1
    try:
        yield
    finally:
        _held.depth -= 1
    if _held.depth == 0 and _pending and threading.current_thread() is threading.main_thread():
        _pending = False
        raise Stopped()
