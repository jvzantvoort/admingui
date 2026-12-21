"""Log records from Python's logging module in admingui's log format (task contract,
section 5): one JSON object a line, appended to $ADMINGUI_LOG_FILE.

Levels map to admingui's severities: DEBUG, INFO, WARNING (WARN), ERROR and CRITICAL
(FATAL); TRACE is below DEBUG. Keys passed in extra= become the record's attributes,
and an exception logged with log.exception() or exc_info= becomes exception.type,
exception.message and exception.stacktrace. Records are tagged with the current stage,
unless extra= gives a "stage".
"""

import json
import logging
import os
import traceback

from . import status, stop, util

TRACE = 5
logging.addLevelName(TRACE, "TRACE")

# Attributes every LogRecord has; anything else on a record came from extra=.
_RECORD_FIELDS = set(vars(logging.LogRecord("", 0, "", 0, "", None, None))) | {
    "message",
    "asctime",
    "stage",
    "taskName",
}


def severity(levelno):
    """admingui's severity for a logging level."""
    for limit, name in (
        (TRACE, "TRACE"),
        (logging.DEBUG, "DEBUG"),
        (logging.INFO, "INFO"),
        (logging.WARNING, "WARN"),
        (logging.ERROR, "ERROR"),
    ):
        if levelno <= limit:
            return name
    return "FATAL"


def attributes(record):
    """The attributes of a record: its extra= keys, the exception and the logger."""
    attrs = {k: v for k, v in vars(record).items() if k not in _RECORD_FIELDS}
    if record.exc_info and record.exc_info[0] is not None:
        etype, evalue, tb = record.exc_info
        attrs["exception.type"] = etype.__name__
        attrs["exception.message"] = str(evalue)
        attrs["exception.stacktrace"] = "".join(traceback.format_exception(etype, evalue, tb))
    if record.name != "root":
        attrs.setdefault("logger", record.name)
    return attrs


class StageFilter(logging.Filter):
    """Tags records with the current stage, unless extra= gave one."""

    def filter(self, record):
        if not hasattr(record, "stage"):
            record.stage = status.default().current()
        return True


class JSONFormatter(logging.Formatter):
    """Formats a record as one line of admingui's log format."""

    def format(self, record):
        out = {
            "time": util.timestamp(record.created),
            "severity_text": severity(record.levelno),
            "body": record.getMessage(),
        }
        sid = getattr(record, "stage", None)
        if sid:
            out["stage"] = sid
        attrs = attributes(record)
        if attrs:
            out["attributes"] = attrs
        return json.dumps(out, ensure_ascii=False, separators=(",", ":"), default=str)


class PlainFormatter(logging.Formatter):
    """Formats a record for a terminal: time, severity, [stage], message, key=value."""

    def format(self, record):
        line = f"{util.timestamp(record.created)[11:23]} {severity(record.levelno):<5}"
        sid = getattr(record, "stage", None)
        if sid:
            line += f" [{sid}]"
        line += " " + record.getMessage()
        attrs = attributes(record)
        stack = attrs.pop("exception.stacktrace", None)
        attrs.pop("logger", None)
        if attrs:
            line += " " + " ".join(f"{k}={v}" for k, v in attrs.items())
        if stack:
            line += "\n" + stack.rstrip()
        return line


class LogFileHandler(logging.Handler):
    """Appends records to a log file, each with a single write. With O_APPEND, lines
    written by other processes of the task never land inside one of ours."""

    def __init__(self, path):
        super().__init__()
        self.path = path
        self.fd = os.open(path, os.O_WRONLY | os.O_APPEND | os.O_CREAT | os.O_CLOEXEC, 0o644)
        self.setFormatter(JSONFormatter())

    def emit(self, record):
        try:
            data = (self.format(record) + "\n").encode("utf-8", "backslashreplace")
            with stop.held():
                with self.lock:
                    view = memoryview(data)
                    while view:
                        view = view[os.write(self.fd, view) :]
        except stop.Stopped:
            raise
        except Exception:
            self.handleError(record)

    def close(self):
        with self.lock:
            if self.fd >= 0:
                os.close(self.fd)
                self.fd = -1
        super().close()


class StderrHandler(logging.StreamHandler):
    """Prints records on stderr, outside admingui."""

    def __init__(self):
        super().__init__()  # sys.stderr
        self.setFormatter(PlainFormatter())


def handler():
    """The handler for this run: the log file, or stderr outside admingui."""
    path = util.env(util.LOG_FILE)
    h = LogFileHandler(path) if path else StderrHandler()
    h.addFilter(StageFilter())
    return h
