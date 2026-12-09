"""Run the UI fixture's test suite; the Bug check recipe calls this."""

import os
import subprocess
import sys


def main():
    here = os.path.dirname(os.path.abspath(__file__))
    argv = [sys.executable, "-m", "pytest", "-p", "no:cacheprovider", "tests"]
    junit = os.environ.get("LF_JUNIT_XML")
    if junit:
        argv.append("--junitxml=" + junit)
    select = os.environ.get("LF_TEST_SELECT")
    if select:
        argv += ["-k", select]
    env = dict(os.environ, PYTHONDONTWRITEBYTECODE="1")
    return subprocess.call(argv, cwd=here, env=env)


if __name__ == "__main__":
    sys.exit(main())
