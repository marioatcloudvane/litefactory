# Environment design reference — #1547

Draft for owner approval. Values marked *pending qN* depend on the open questions in RESEARCH_BRIEF.md.

## Configuration split

Installation (`config.yaml`, owner of the machine):

```yaml
environments:
  base_url: https://stage.cloudvane.at   # required when the block exists
  routing: path                          # path (built first) | subdomain (later)
  ingress: nginx                         # adapter name; nginx built first
  max_concurrent: 3
  ttl_hours: 72
  access:
    basic_auth_keychain: lf-env-basic    # reference only, never a value (pending q4)
    ip_allowlist: []                     # optional
```

Repository (`.litefactory/services.yaml`, read from the admitted commit):

```yaml
version: 1
integration_branch: stage                # opt-in; absent = today's base
services:
  cockpit:
    compose: deploy/compose.yml
    health: /healthz
    seed_state: initialized              # name from the companion test issue
    e2e: playwright                      # none | playwright | cli
    resources: {cpus: "1.0", memory: 1g}
```

## Lifecycle of one task environment

```mermaid
stateDiagram-v2
  [*] --> requested
  requested --> queued: "cap reached"
  queued --> provisioning: "slot free"
  requested --> provisioning
  provisioning --> healthy: "health + HTTPS + smoke pass"
  provisioning --> failed: "gate fails"
  healthy --> torn_down: "ship / reject / TTL"
  failed --> torn_down: "always"
  torn_down --> [*]
```

Each environment has one durable factory record: name `<service>-<task>`, image digest, URL, created, expires, state. Teardown is idempotent and removes container, database, volume, secrets and route.

## Flow placement (recommended, pending q5)

```mermaid
flowchart LR
  S["story merged"] --> C["full suite on feature head"]
  C -->|"red"| P["stop merges, report on parent"]
  C -->|"green"| N["next story"]
  N --> V["Validate"]
  V -->|"assessed"| E["integration + e2e on throwaway env"]
  E --> U["acceptance env up, URL in report"]
  U -->|"ship"| T["merge to stage, teardown"]
  U -->|"implement / TTL"| T2["teardown"]
```

## Execution path (pending q2, q3)

Recommended: GitHub-hosted ARM64 runner builds and tests on PR, pushes image to GHCR; factory dispatches the repository's `environment` workflow (inputs: action up|down, service, task, digest) which runs on the self-hosted runner on the host; factory reads the run result and the posted URL through the existing Actions observer.
