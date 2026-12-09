# Named-state conftest hook

The test engineer copies this hook into the repository's top-level `conftest.py` (the one next to `pytest.ini` or `pyproject.toml`) in the setup and adoption task, and keeps it there. It is a thin shim: the decisions are made by `litefactory testenv collect`, the copies come from `litefactory testenv request`.

What it does:

- Registers the `state` marker: `@pytest.mark.state("initialized")` on a test, its class or the module (`pytestmark`).
- At collection it sends every test id and its declared state to `litefactory testenv collect`. Before adoption (`adopted: false` or no `.litefactory/test-states.yaml`) an undeclared test runs in the legacy state and gets a warning that names it. After adoption (`adopted: true`) collection fails with a message naming every undeclared test.
- Each pytest process (each xdist worker, see `PYTEST_XDIST_WORKER`) requests one copy per declared state the first time a test of that state runs, and sets `TEST_DATABASE_URL`, `TEST_BASE_URL` (when the state runs an app) and the `LF_TESTENV_*` variables for every test of that state. At session end it releases its copies as dirty.
- The CLI path comes from `LF_TESTENV_CLI` (default `litefactory`). When the CLI is not available, or the test environment is not configured on this machine, the hook changes nothing: tests use the `TEST_DATABASE_URL` already in the environment.

Tests share their process's copy of a state, one test after another. Keep each test independent of rows another test leaves behind (a transaction per test, or unique data), because the order is random and tests run in parallel.

```python
"""Named database states for the test suite (litefactory test environment)."""

import json
import os
import pathlib
import shutil
import subprocess

import pytest

LF_CLI = os.environ.get("LF_TESTENV_CLI", "litefactory")
LF_TIMEOUT = 900
_STATE_FILE = pathlib.Path(".litefactory") / "test-states.yaml"


def _repo_dir(config):
    start = pathlib.Path(config.rootpath).resolve()
    for d in (start, *start.parents):
        if (d / _STATE_FILE).is_file() or (d / ".git").exists():
            return str(d)
    return str(start)


def _cli():
    return shutil.which(LF_CLI)


def _declared_state(item):
    marker = item.get_closest_marker("state")
    return marker.args[0] if marker and marker.args else ""


def pytest_configure(config):
    config.addinivalue_line("markers", "state(name): the named database state this test runs in")
    config._lf_states = {}
    config._lf_copies = {}
    config._lf_failed = {}


def pytest_collection_modifyitems(session, config, items):
    cli = _cli()
    if cli is None:
        return
    payload = {"tests": [{"id": item.nodeid, "state": _declared_state(item)} for item in items]}
    proc = subprocess.run(
        [cli, "testenv", "collect", "--repo-dir", _repo_dir(config)],
        input=json.dumps(payload),
        capture_output=True,
        text=True,
        timeout=LF_TIMEOUT,
    )
    if proc.returncode != 0:
        raise pytest.UsageError("named-state collection failed:\n" + (proc.stderr.strip() or proc.stdout.strip()))
    result = json.loads(proc.stdout)
    by_id = {item.nodeid: item for item in items}
    legacy = [t for t in result["tests"] if t["legacy"]]
    for test, warning in zip(legacy, result.get("warnings") or []):
        by_id[test["id"]].warn(pytest.PytestWarning(warning))
    config._lf_states = {t["id"]: t["state"] for t in result["tests"]}


def _copy_env(config, state):
    if state in config._lf_copies:
        return config._lf_copies[state]
    if state in config._lf_failed:
        return None
    cli = _cli()
    proc = subprocess.run(
        [cli, "testenv", "request", "--state", state, "--repo-dir", _repo_dir(config), "--env"],
        capture_output=True,
        text=True,
        timeout=LF_TIMEOUT,
    )
    if proc.returncode != 0:
        worker = os.environ.get("PYTEST_XDIST_WORKER", "main")
        config._lf_failed[state] = proc.stderr.strip()
        config.issue_config_time_warning(
            pytest.PytestWarning(
                f"no copy of state {state!r} for process {worker}; using TEST_DATABASE_URL from the environment: {proc.stderr.strip()}"
            ),
            stacklevel=2,
        )
        return None
    env = dict(line.split("=", 1) for line in proc.stdout.splitlines() if "=" in line)
    config._lf_copies[state] = env
    return env


@pytest.fixture(autouse=True)
def _lf_named_state(request, monkeypatch):
    config = request.config
    state = config._lf_states.get(request.node.nodeid, "")
    if not state:
        yield
        return
    env = _copy_env(config, state)
    for name, value in (env or {}).items():
        monkeypatch.setenv(name, value)
    yield


def pytest_sessionfinish(session, exitstatus):
    config = session.config
    cli = _cli()
    for env in getattr(config, "_lf_copies", {}).values():
        subprocess.run(
            [cli, "testenv", "release", "--id", env["LF_TESTENV_ID"], "--dirty", "--repo-dir", _repo_dir(config)],
            capture_output=True,
            text=True,
            timeout=LF_TIMEOUT,
        )
```

If the repository already has a top-level `conftest.py`, merge the hook into it: keep the existing fixtures, add the functions above, and combine any existing `pytest_configure` or `pytest_collection_modifyitems` with these instead of defining them twice.
