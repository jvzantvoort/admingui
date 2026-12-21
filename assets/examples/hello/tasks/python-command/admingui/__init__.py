"""admingui: log records and status for admingui tasks written in Python.

    import admingui as ag

    log = ag.setup()                     # the root logger writes to $ADMINGUI_LOG_FILE
    log.info("Fetched %d invoices", n, extra={"invoice.count": n})   # extra: attributes

    with ag.stage("fetch", "Fetch data"):   # RUNNING; SUCCESS, or FAILED on an exception
        ag.stage_progress("fetch", 0.4)
        result = ag.run_command(["df", "-h"])   # each output line is a log record
    ag.stage_skip("upload", "dry run")
    ag.set_message("Done")
    ag.set_progress(1)
    ag.die("cannot continue", 3)          # a FATAL record, fail the stage, exit 3

The modules:

    log      log records: formatters and handlers for the logging module
    status   the status file, and the run's message and progress
    stages   stage changes and the stage() block
    command  run_command
    stop     SIGTERM as the Stopped exception
    task     setup() and die()

Outside admingui (no $ADMINGUI_LOG_FILE), log lines are printed to stderr and the status
is kept in memory, so a script can be tried by hand.
"""

from .command import CommandResult, run_command
from .log import TRACE
from .stages import (
    current_stage,
    stage,
    stage_end,
    stage_message,
    stage_progress,
    stage_skip,
    stage_start,
)
from .status import set_message, set_progress
from .stop import Stopped
from .task import die, setup

__version__ = "0.1.0"

__all__ = [
    "TRACE",
    "Stopped",
    "CommandResult",
    "setup",
    "stage",
    "stage_start",
    "stage_end",
    "stage_skip",
    "stage_message",
    "stage_progress",
    "current_stage",
    "set_message",
    "set_progress",
    "run_command",
    "die",
]
