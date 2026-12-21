"""Setting up a task: logging, Stop and uncaught exceptions; and die()."""

import logging
import sys

from . import log, stages, stop, util


def setup(level=logging.DEBUG, name=None, handle_stop=True):
    """Sends all logging to admingui and returns a logger.

    The root logger gets admingui's handler, so loggers of the libraries the task uses
    write to the log too. The logger returned is named after the task ($ADMINGUI_TASK)
    unless a name is given. With handle_stop, SIGTERM raises Stopped in the main
    thread. Uncaught exceptions are logged, fail the current stage, and warnings are
    logged.
    """
    logging.basicConfig(level=level, handlers=[log.handler()], force=True)
    logging.captureWarnings(True)
    logger = logging.getLogger(name or util.task_name())

    def excepthook(etype, evalue, tb):
        if issubclass(etype, KeyboardInterrupt):
            sys.__excepthook__(etype, evalue, tb)
            return
        logger.critical("Uncaught %s: %s", etype.__name__, evalue, exc_info=(etype, evalue, tb))
        sid = stages.current_stage()
        if sid:
            stages.stage_end(sid, "FAILED", f"{etype.__name__}: {evalue}")

    sys.excepthook = excepthook
    if handle_stop:
        stop.install()
    return logger


def die(message, status=1):
    """Logs a FATAL record, fails the current stage and exits with status."""
    logging.getLogger(util.task_name()).critical("%s", message)
    sid = stages.current_stage()
    if sid:
        stages.stage_end(sid, "FAILED", message)
    sys.exit(status)
