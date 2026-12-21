"""Running a command and logging every line it prints."""

import collections
import contextlib
import logging
import os
import subprocess
import threading
import time

from . import status, util

CommandResult = collections.namedtuple(
    "CommandResult", ["returncode", "stdout_lines", "stderr_lines", "seconds"]
)
CommandResult.__doc__ = """What run_command returns.

returncode is the exit status, 128+n if the command was killed by signal n;
stdout_lines and stderr_lines count the lines it printed; seconds is how long it ran.
"""


def run_command(
    argv, logger=None, stdout_level=logging.INFO, stderr_level=logging.WARNING, output=None, **popen
):
    """Runs a command and logs every line it prints, with the attribute stream (stdout
    or stderr), at stdout_level or stderr_level, tagged with the stage it runs in.

    With output (a path or a text file), the lines are also written there. Further
    keyword arguments go to subprocess.Popen, for example cwd= or env=. The command is
    not run by a shell: pass ["sh", "-c", "..."] for that.
    """
    log = logger or logging.getLogger(util.task_name())
    sid = status.default().current()  # the reader threads log with this stage
    counts = {"stdout": 0, "stderr": 0}
    write_lock = threading.Lock()
    with contextlib.ExitStack() as stack:
        out = None
        if isinstance(output, (str, os.PathLike)):
            out = stack.enter_context(open(output, "a", encoding="utf-8"))
        elif output is not None:
            out = output

        started = time.monotonic()
        proc = subprocess.Popen(
            list(argv),
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            errors="replace",
            bufsize=1,
            **popen,
        )

        def read(pipe, name, level):
            for line in pipe:
                line = line.rstrip("\r\n")
                counts[name] += 1
                log.log(level, "%s", line, extra={"stream": name, "stage": sid})
                if out is not None:
                    with write_lock:
                        out.write(line + "\n")

        readers = [
            threading.Thread(target=read, args=(proc.stdout, "stdout", stdout_level), daemon=True),
            threading.Thread(target=read, args=(proc.stderr, "stderr", stderr_level), daemon=True),
        ]
        for t in readers:
            t.start()
        try:
            rc = proc.wait()
        except BaseException:
            # Stopped: the command got SIGTERM too, as part of the task's process group.
            with contextlib.suppress(OSError):
                proc.terminate()
            raise
        for t in readers:
            t.join()
        # Not on Stop: the readers may still be reading them.
        proc.stdout.close()
        proc.stderr.close()
        if out is not None:
            out.flush()
    if rc < 0:
        rc = 128 - rc
    return CommandResult(rc, counts["stdout"], counts["stderr"], time.monotonic() - started)
