# Story-003 shared contract (lead-owned; read, do not edit)

Graph: teams/source/base-team/implement/implement.dot already holds every new node, outcome and edge (lead wrote it). Do not change node names or outcomes; tell the lead if you must.

## New graph actions (Go names: graphexec constants + ActionSpec funcs, Mode agent.ModeImplement)
| action | outcomes | owner | meaning |
|---|---|---|---|
| lf_implement_tests_due | due,done | T-003 | due when this parent+generation has no finished test preparation (env_prepare built/none recorded) |
| lf_implement_test_needs | recorded,retry | T-003 | reads the test manager's accepted answer (lf_source=test_prepare): completed -> store its comment as the environment needs for the generation -> recorded; else retry |
| lf_implement_adoption | adopt,adopted | T-003 | reads the feature checkout: testenv.Adopted(repoDir) false (no state file, or adopted: false) -> adopt |
| lf_implement_tests_saved | saved,refused,blocked | T-003 | reads test engineer answer (lf_source); completed: check changed paths with testscope.EngineerAllowed; any product path -> refused (reason names files, passed to the retry); else rt.save -> saved. blocked -> blocked |
| lf_implement_env_prepare | built,none,repair | T-003 | no state file or no service configured -> none; testenv build + health of every declared state; failure after one rebuild -> repair (reason to the test engineer); success -> built; records preparation done |
| lf_implement_engineer_due | due,done | T-003 | due once per generation until a test_engineer answer was saved |
| lf_implement_scope | kept,refused | T-003 | worker path: diff of the story branch vs its base (merge-base with feature branch) touching testscope.WorkerDenied paths -> refused with reason recorded as the attempt's failure |
| lf_implement_story_tests | green,red,none | T-004 | worker path: runs the recipe's full-phase commands in the worker worktree with LF_TEST_SELECT = the story's TP ids; none when no test in the checkout carries one of the story's TP ids |
| lf_implement_merge_gate | open,stopped,recheck | T-004 | latest after-merge suite of this parent+generation: none or clean -> open; regression and feature head unchanged -> stopped; regression and head moved -> recheck |
| lf_implement_suite | clean,regression,retry | T-004 | full suite on the feature head under the suite lock, random order + parallel, JUnit per-test history, confirm-once rerun |
| lf_implement_regression | published | T-004 | posts the regression report (tests, last green commit, the merge that broke it) on the parent |

## Environment variables the factory sets for suite / story-test commands (stack-neutral; stacks honour them)
- LF_JUNIT_XML: absolute path where the run writes JUnit XML.
- LF_TEST_SEED: integer random-order seed chosen and recorded by the factory.
- LF_TEST_SELECT: optional selection expression; for python, passed as `-k` (e.g. "tp_010 or tp_011").
- LF_TEST_PARALLEL: "auto" to request parallel processes.

## Test naming
Planned tests carry their TP id in the test name, lower-case with underscore: TP-010 -> `tp_010` (python: `def test_tp_010_...`). Go helper: testscope.TPSelector(ids []string) string -> "tp_010 or tp_011"; testscope.TPToken("TP-010") -> "tp_010".

## Scope globs (package internal/testscope, owned by T-003)
- Test files: the existing validate-repair testFilePattern (internal/turn/validate_repair.go) moved/copied into testscope.IsTestPath.
- State files: `.litefactory/**`, any `conftest.py`, `**/seeds/**`, `docker-compose*.y*ml`, `compose*.y*ml`.
- Pipeline files: `.github/workflows/**`, `.gitlab-ci.yml`, `Makefile` is NOT pipeline (product).
- WorkerDenied(path) = IsTestPath || IsStatePath. EngineerAllowed(path) = IsTestPath || IsStatePath || IsPipelinePath || under `.aiteam/`.

## State file (internal/testenv, owned by T-002)
`.litefactory/test-states.yaml` gains `adopted: bool` (default false) and `legacy: <state>` (default "initialized" when declared). testenv.Adopted(repoDir) (bool, error): false with nil error when the file is missing.
testenv.Collect(file *StateFile /* nil when missing */, tests []CollectedTest{ID, State string}) (CollectResult{Tests []Resolved{ID, State, Legacy bool}, Warnings []string}, error): before adoption an undeclared test resolves to the legacy state with a warning naming it; after adoption an undeclared test is an error that names it; a declared unknown state is an error.
