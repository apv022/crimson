"""Runs unittest discovery and writes one JSON line per test."""
import json
import os
import sys
import time
import traceback
import unittest

root, report, select = sys.argv[1:4]
sys.path[0] = root
out = open(report, "w", encoding="utf-8")


def emit(**row):
    out.write(json.dumps(row) + "\n")
    out.flush()


def where(err):
    """The innermost frame that is in the project."""
    found = ("", 0)
    kind, value, tb = err
    if isinstance(value, SyntaxError) and value.filename:
        return value.filename, value.lineno or 0
    for frame in traceback.extract_tb(tb):
        if os.path.abspath(frame.filename).startswith(root + os.sep):
            found = (os.path.abspath(frame.filename), frame.lineno or 0)
    return found


class Result(unittest.TextTestResult):
    def startTest(self, test):
        super().startTest(test)
        self.began = time.perf_counter()
        self.bad = False

    def row(self, test, status, message="", place=("", 0)):
        emit(name=test.id(), status=status, seconds=time.perf_counter() - getattr(self, "began", time.perf_counter()),
             message=message, file=place[0], line=place[1])

    def failed(self, test, err):
        self.bad = True
        text = "".join(traceback.format_exception_only(err[0], err[1])).strip()
        self.row(test, "fail", text, where(err))

    def addSuccess(self, test):
        super().addSuccess(test)
        if not self.bad:
            self.row(test, "pass")

    def addFailure(self, test, err):
        super().addFailure(test, err)
        self.failed(test, err)

    def addError(self, test, err):
        super().addError(test, err)
        self.failed(test, err)

    def addSubTest(self, test, subtest, err):
        super().addSubTest(test, subtest, err)
        if err is not None:
            self.failed(subtest, err)

    def addSkip(self, test, reason):
        super().addSkip(test, reason)
        self.row(test, "skip", reason)

    def addExpectedFailure(self, test, err):
        super().addExpectedFailure(test, err)
        self.row(test, "pass", "failed as expected")

    def addUnexpectedSuccess(self, test):
        super().addUnexpectedSuccess(test)
        self.row(test, "fail", "passed, but was expected to fail")


loader = unittest.TestLoader()
if select:
    loader.testNamePatterns = ["*" + select + "*"]
suite = loader.discover(root, top_level_dir=root)
runner = unittest.TextTestRunner(stream=sys.stdout, verbosity=2, resultclass=Result)
ok = runner.run(suite).wasSuccessful()
emit(name="", status="done")
sys.exit(0 if ok else 1)
