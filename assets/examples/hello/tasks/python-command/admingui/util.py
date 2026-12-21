"""Small helpers shared by the other modules."""

import datetime
import os
import time

# The environment admingui gives a task (task contract, section 3).
LOG_FILE = "ADMINGUI_LOG_FILE"
STATUS_FILE = "ADMINGUI_STATUS_FILE"
STAGES = "ADMINGUI_STAGES"
TASK = "ADMINGUI_TASK"


def env(name):
    """The value of an environment variable, or None when it is unset or empty."""
    return os.environ.get(name) or None


def task_name():
    """The name loggers get by default: the task's ID, or "task"."""
    return env(TASK) or "task"


def timestamp(t=None):
    """An RFC 3339 time in UTC with microseconds, as admingui writes it."""
    if t is None:
        t = time.time()
    d = datetime.datetime.fromtimestamp(t, datetime.timezone.utc)
    return d.strftime("%Y-%m-%dT%H:%M:%S.%fZ")


def fraction(p):
    """Reads a progress value: a number from 0 to 1, or a percentage such as "40%"."""
    if isinstance(p, str) and p.strip().endswith("%"):
        p = float(p.strip()[:-1]) / 100
    p = float(p)
    if not 0 <= p <= 1:
        raise ValueError(f"progress must be between 0 and 1, or a percentage: {p!r}")
    return p
