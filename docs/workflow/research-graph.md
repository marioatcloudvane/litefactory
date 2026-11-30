# Research

[Documentation](../README.md) · [Workflow guide](../guides/workflow.md)

Research understands a request before anyone solves it. It reads the real code, asks you what it cannot decide, and ends with a brief that Plan can use. Start it with `/research <text>` (see [owner commands](../guides/owner-commands.md)).

Research always runs as a graph. The flow is written in `teams/source/base-team/research/research.dot`; the code only supplies the steps. There is no repository setting that changes the route.

## One agent, one question at a time

One Research agent studies the request against the code, drafts the scope, and then asks you one question at a time: the one whose answer changes the most other questions. Every open question is kept in `RESEARCH_QUESTIONS.md`, which each comment links. After each answer the agent updates the list, drops what the answer settled, and asks a deeper follow-up or the next question. It finishes when no open question would change the goal or the in and out of scope; the rest are recorded as assumptions. Reply `proceed` to end the questions early: every open question takes its recommended answer. Your reply `done` to a review accepts the brief.

The agent writes `RESEARCH_BRIEF.md` (the brief) and `RESEARCH_QUESTIONS.md` (the question list) into the session directory.

## Waiting for you

Questions and reviews wait for an authenticated reply from the owner in the issue thread. Waiting has no time limit and does not hold a worker. A reply counts once, only if it is for this task and newer than the comment it answers. Writing "no questions" in your instruction turns questions off.

## Limits and failures

- Each loop, agent, question and brief step is limited to eight passes per run. The limits are kept across your replies. The final report is published once.
- A failed agent step posts a failure report and stops. Nothing is retried by itself.
- Closing the issue, retiring the task or switching mode stops a running Research. Work in the worktree is kept.
- If the same instructions are still current, a later pass can resume the agent's session. If they changed, the session starts over with the saved findings. A refused resume gets one fresh start with the full role, skills and saved context.

Finishing Research does not select Plan. When you are happy with the brief, ask for `/plan`.

## Usage and logs

Every run is recorded with its graph step, attempt and provider invocation, so `litefactory logs` and `litefactory meter` can show where time and tokens went. A missing counter is shown as unknown (see [usage meter](../meter.md)).

See also: [Plan](plan-graph.md), [MCP](../guides/mcp.md) for how Research can propose new issues.
