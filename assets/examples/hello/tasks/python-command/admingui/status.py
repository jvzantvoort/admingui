"""The run's status in $ADMINGUI_STATUS_FILE (task contract, section 6).

The file is the only state. Every change reads it, changes it and writes it back
through a temporary file that is renamed into place, while holding a lock (flock) on
its directory. Other processes of the task that update the status the same way, such
as shell scripts that use admingui's bash library, see each other's changes, and
fields this package does not know are kept.

Without $ADMINGUI_STATUS_FILE, outside admingui, the status is kept in memory only.
"""

import contextlib
import fcntl
import json
import os
import re
import threading

from . import stop, util

STATES = ("PENDING", "RUNNING", "SUCCESS", "FAILED", "SKIPPED", "UNKNOWN")
END_STATES = ("SUCCESS", "FAILED", "SKIPPED")

_STAGE_ID = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._-]*$")


def check_id(sid):
    """Raises ValueError unless sid is a valid stage ID."""
    if not isinstance(sid, str) or not _STAGE_ID.match(sid):
        raise ValueError(
            f'invalid stage ID {sid!r} (letters, digits, ".", "_" and "-", '
            "starting with a letter or digit)"
        )


@contextlib.contextmanager
def _dir_lock(path):
    fd = os.open(path, os.O_RDONLY | os.O_CLOEXEC)
    try:
        fcntl.flock(fd, fcntl.LOCK_EX)  # retried on EINTR by Python
        yield
    finally:
        os.close(fd)  # releases the lock


def find_stage(doc, sid, create=True):
    """The stage with this ID in a status document; added as PENDING if missing."""
    stages = doc.setdefault("stages", [])
    for s in stages:
        if isinstance(s, dict) and s.get("id") == sid:
            return s
    if not create:
        return None
    s = {"id": sid, "state": "PENDING"}
    stages.append(s)
    return s


def current_of(doc):
    """The stage started last that is still RUNNING, or None."""
    best, when = None, ""
    for s in doc.get("stages") or []:
        if not isinstance(s, dict) or s.get("state") != "RUNNING":
            continue
        started = s.get("started_at") or ""
        # RFC 3339 UTC times of the same precision sort as strings; on a tie, the
        # later stage in the list wins.
        if best is None or started >= when:
            best, when = s.get("id"), started
    return best


class Status:
    """A status file, or a status in memory when path is None."""

    def __init__(self, path=None, declared=()):
        self.path = path
        self.declared = [s for s in declared if _STAGE_ID.match(s)]
        self.lock = threading.RLock()
        self._memory = None
        self._cached = (None, None)  # (file identity, current stage)

    def _new(self):
        doc = {"schema_version": 1, "updated_at": util.timestamp(), "stages": []}
        for sid in self.declared:
            find_stage(doc, sid)
        return doc

    def read(self):
        """The status document; a new one when there is none yet."""
        if self.path is None:
            if self._memory is None:
                self._memory = self._new()
            return self._memory
        try:
            with open(self.path, encoding="utf-8") as f:
                doc = json.load(f)
        except FileNotFoundError:
            return self._new()
        if not isinstance(doc, dict):
            raise ValueError(f"{self.path}: not a JSON object")
        return doc

    def update(self, change):
        """Calls change(doc) on the status document and stores the result."""
        with self.lock, stop.held():
            if self.path is None:
                change(self.read())
                return
            with _dir_lock(os.path.dirname(os.path.abspath(self.path))):
                doc = self.read()
                change(doc)
                doc.setdefault("schema_version", 1)
                doc["updated_at"] = util.timestamp()
                self._write(doc)
            self._cached = (None, None)

    def _write(self, doc):
        tmp = f"{self.path}.{os.getpid()}.tmp"
        try:
            with open(tmp, "w", encoding="utf-8", errors="backslashreplace") as f:
                json.dump(doc, f, ensure_ascii=False, separators=(",", ":"))
                f.write("\n")
            os.replace(tmp, self.path)
        except BaseException:
            with contextlib.suppress(OSError):
                os.remove(tmp)
            raise

    def current(self):
        """The stage log records are tagged with, or None. Never raises."""
        with self.lock:
            if self.path is None:
                return current_of(self.read())
            try:
                st = os.stat(self.path)
            except OSError:
                return None
            key = (st.st_ino, st.st_mtime_ns, st.st_size)
            if self._cached[0] != key:
                try:
                    self._cached = (key, current_of(self.read()))
                except (OSError, ValueError):
                    return None
            return self._cached[1]

    def stage_state(self, sid):
        """The state of a stage, or None if the status does not list it."""
        with self.lock:
            try:
                s = find_stage(self.read(), sid, create=False)
            except (OSError, ValueError):
                return None
            return s.get("state") if s else None


_default = None
_default_lock = threading.Lock()


def default():
    """The status of this run, as the environment names it."""
    global _default
    path = util.env(util.STATUS_FILE)
    declared = (util.env(util.STAGES) or "").split()
    with _default_lock:
        if _default is None or _default.path != path or _default.declared != declared:
            _default = Status(path, declared)
        return _default


def set_message(message):
    """Sets the run's overall message."""

    def change(doc):
        doc["message"] = str(message)

    default().update(change)


def set_progress(progress):
    """Sets the run's overall progress: 0 to 1, or a percentage such as "40%"."""
    p = util.fraction(progress)

    def change(doc):
        doc["progress"] = p

    default().update(change)
