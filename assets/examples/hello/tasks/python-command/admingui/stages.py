"""Stages: start, end, skip, message and progress, and the stage() block."""

import contextlib
import logging

from . import status, stop, util


def current_stage():
    """The stage log records are tagged with: the stage started last that is still
    RUNNING, or None."""
    return status.default().current()


def stage_start(sid, name=None):
    """The stage is RUNNING, and later log records are tagged with it."""
    status.check_id(sid)

    def change(doc):
        s = status.find_stage(doc, sid)
        if name is not None:
            s["name"] = str(name)
        s["state"] = "RUNNING"
        s["started_at"] = util.timestamp()
        s.pop("ended_at", None)
        s.pop("progress", None)

    status.default().update(change)


def stage_end(sid, state="SUCCESS", message=None):
    """Ends the stage: SUCCESS (the default), FAILED or SKIPPED."""
    status.check_id(sid)
    if state not in status.END_STATES:
        raise ValueError(f"stage state must be SUCCESS, FAILED or SKIPPED, not {state!r}")

    def change(doc):
        s = status.find_stage(doc, sid)
        s["state"] = state
        s["ended_at"] = util.timestamp()
        if message is not None:
            s["message"] = str(message)
        if state == "SUCCESS":
            s.pop("progress", None)

    status.default().update(change)


def stage_skip(sid, message=None):
    """Marks the stage SKIPPED."""
    stage_end(sid, "SKIPPED", message)


def stage_message(sid, message):
    """Sets the stage's message."""
    status.check_id(sid)

    def change(doc):
        status.find_stage(doc, sid)["message"] = str(message)

    status.default().update(change)


def stage_progress(sid, progress):
    """Sets the stage's progress: 0 to 1, or a percentage such as "40%"."""
    status.check_id(sid)
    p = util.fraction(progress)

    def change(doc):
        status.find_stage(doc, sid)["progress"] = p

    status.default().update(change)


def _running(sid):
    return status.default().stage_state(sid) in (None, "RUNNING")


@contextlib.contextmanager
def stage(sid, name=None):
    """Runs a block as a stage: SUCCESS when it ends, FAILED if it raises.

    A stage that the block ended itself (stage_end, stage_skip, die) is left as it is.
    """
    try:
        stage_start(sid, name)  # a Stop during it is raised here, inside the try
        yield
    except BaseException as e:
        if _running(sid):
            if isinstance(e, stop.Stopped):
                logging.getLogger(util.task_name()).warning("Stopped")
                stage_end(sid, "FAILED", "stopped")
            elif isinstance(e, SystemExit):
                stage_end(sid, "FAILED", f"exit status {e.code}")
            else:
                stage_end(sid, "FAILED", f"{type(e).__name__}: {e}")
        raise
    if _running(sid):
        stage_end(sid)
