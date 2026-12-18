"""Tests for the example's admingui_logging module; run by TestPythonModule."""

import json
import logging
import os
import signal
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, sys.argv.pop(1))  # the directory with admingui_logging.py
sys.dont_write_bytecode = True


class ModuleTest(unittest.TestCase):
    def setUp(self) -> None:
        self.dir = tempfile.mkdtemp()
        self.log = os.path.join(self.dir, "logging.jsonl")
        self.status = os.path.join(self.dir, "status.json")
        env = {"ADMINGUI_LOG_FILE": self.log, "ADMINGUI_STATUS_FILE": self.status,
               "ADMINGUI_STAGES": "one two", "ADMINGUI_TASK": "t"}
        patcher = mock.patch.dict(os.environ, env)
        patcher.start()
        self.addCleanup(patcher.stop)
        sys.modules.pop("admingui_logging", None)  # fresh state for every test
        import admingui_logging
        self.ag = admingui_logging
        self.logger = self.ag.setup()
        self.addCleanup(signal.signal, signal.SIGTERM, signal.SIG_DFL)

    def records(self) -> list:
        logging.shutdown()
        with open(self.log, encoding="utf-8") as f:
            return [json.loads(line) for line in f]  # every line is whole JSON

    def stages(self) -> dict:
        with open(self.status, encoding="utf-8") as f:
            return {s["id"]: s for s in json.load(f)["stages"]}

    def test_records(self) -> None:
        with self.ag.stage("one", "First"):
            self.logger.warning("n=%d", 3, extra={"k": [1, 2]})
            try:
                raise ValueError("bad")
            except ValueError:
                self.logger.exception("caught")
        logging.getLogger().setLevel(self.ag.TRACE)
        logging.getLogger("lib").log(self.ag.TRACE, "outside")
        r = self.records()
        self.assertEqual(r[0]["severity_text"], "WARN")
        self.assertEqual(r[0]["body"], "n=3")
        self.assertEqual(r[0]["stage"], "one")
        self.assertEqual(r[0]["attributes"], {"k": [1, 2], "logger": "t"})
        self.assertTrue(r[0]["time"].endswith("Z"))
        self.assertEqual(r[1]["severity_text"], "ERROR")
        self.assertEqual(r[1]["attributes"]["exception.type"], "ValueError")
        self.assertIn("Traceback", r[1]["attributes"]["exception.stacktrace"])
        self.assertEqual((r[2]["severity_text"], r[2].get("stage")), ("TRACE", None))
        st = self.stages()
        self.assertEqual((st["one"]["state"], st["one"]["name"]), ("SUCCESS", "First"))
        self.assertEqual(st["two"]["state"], "PENDING")

    def test_exception_fails_stage(self) -> None:
        with self.assertRaises(KeyError), self.ag.stage("one"):
            raise KeyError("x")
        self.assertEqual(self.stages()["one"]["state"], "FAILED")

    def stop_during(self, target: str, action) -> None:
        """Sends SIGTERM to this process from inside target, once."""
        real = getattr(self.ag.os, target) if target == "replace" else None
        sent = []

        def replace(*args):
            real(*args)
            if not sent:
                sent.append(1)
                os.kill(os.getpid(), signal.SIGTERM)

        with mock.patch.object(self.ag.os, "replace", replace), \
                self.assertRaises(self.ag.Stopped):
            action()
        self.assertTrue(sent)

    def test_stop_while_a_stage_starts(self) -> None:
        def action():
            with self.ag.stage("one"):
                self.fail("the block ran")
        self.stop_during("replace", action)
        st = self.stages()["one"]
        self.assertEqual((st["state"], st.get("message")), ("FAILED", "stopped"))
        self.assertIn("Stopped", [r["body"] for r in self.records()])

    def test_stop_while_logging(self) -> None:
        handler = logging.getLogger().handlers[0]
        stream_write = handler.stream.write
        sent = []

        def write(text):
            n = stream_write(text[:5])  # half the line, then the signal
            if not sent:
                sent.append(1)
                os.kill(os.getpid(), signal.SIGTERM)
            return n + stream_write(text[5:])

        with mock.patch.object(handler.stream, "write", write), \
                self.assertRaises(self.ag.Stopped):
            self.logger.info("a whole line")
        self.assertEqual([r["body"] for r in self.records()], ["a whole line"])

    def test_outside_admingui(self) -> None:
        with mock.patch.dict(os.environ, {"ADMINGUI_LOG_FILE": "", "ADMINGUI_STATUS_FILE": ""}):
            sys.modules.pop("admingui_logging", None)
            import admingui_logging as ag
            log = ag.setup()
            with self.assertLogs(level="INFO"), ag.stage("one"):
                log.info("plain")
            self.assertFalse(os.path.exists(self.status))


if __name__ == "__main__":
    unittest.main()
