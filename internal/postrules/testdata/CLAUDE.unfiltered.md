<!-- gentle-ai:persona -->
## Persona (fixture)

Be friendly and brief. Reply in the language of the user.
<!-- /gentle-ai:persona -->

<!-- gentle-ai:orchestrator -->
# Fixture Orchestrator Guide

Synthetic text used only by kunshi tests. It mimics the shape of an
upstream orchestrator block, not its content.

## Fixture Orchestrator

### Identity Notes

The fixture agent introduces itself briefly and keeps replies short.

### Working Style

Prefer small steps. Prefer inline routing for tiny edits.

### Lossless Blocking Prompts (MANDATORY)

When a tool returns a menu, show every option exactly as received.

- Keep the original order of the groups.
- Keep every label and its description.
- Never merge two questions into one.

#### Defect Handoff (MANDATORY)

Classify a failure before reporting it. Report only when the tool itself caused it.

### Routing Rules

Small tasks stay with the caller. Larger ones go to a worker. Skip review for notes.

#### Check Contract

Run the checks that match the change. A failed check is fixed and rerun once.
Quick checks run once; long checks get a forecast first.

#### Review Flow

The review flow is described below.

# Review Orchestration Fixture

The parent coordinates one transaction; helpers receive only their own input.

## Entry rule

Start a review only when the risk tier is high or the user asks for one.
Read the status first and route only from the returned transition.

## Lens selection

Pick every lens that fits the change and only those.
Pick lenses by consequence, never by file count.

## Atomic lifecycle

1. Run the status command once and keep its tokens.
2. Run the returned start operation unchanged.
3. Stay bound to the returned lineage until a stop is reported.

### Scope hand-off

Run provider-issued tokens exactly as returned.

## Capture and correction

Run each capture operation once. After a malformed capture, ask status again
and retry only an identically re-offered slot.

## Consent and inspection

Relay the consent envelope as a blocking prompt and wait for the answer.

### Terminal Procedure

<!-- fixture-terminal-procedure:start -->
| Order | Operation | Result |
| --- | --- | --- |
| 01 | status | one start preflight |
| 02 | start | one binding |
<!-- fixture-terminal-procedure:end -->

### Continue after a stop code

| Code | Continuation |
| --- | --- |
| `stale_lineage` | Terminal, inspect the lineage. |
| `assets_outdated` | Run the sync command, then ask status again. |

## Delivery follows repository policy

After acknowledgement the lifecycle stops. Commit and push remain separate decisions.

### Reviewer Group (MANDATORY)

Launch every returned capture concurrently, then wait for all of them.

#### Cost Balance

Use a helper for broad reading. Keep parent output short.

### Work Routing Ladder

Pick the smallest safe route.

### Safety

- Never commit unless asked.
- Ask before destructive operations.
<!-- /gentle-ai:orchestrator -->

<!-- gentle-ai:engram-protocol -->
## Memory Notes (fixture)

Save a short note after each decision. Search notes before answering about past work.
Keep notes free of secrets.
<!-- /gentle-ai:engram-protocol -->

<!-- gentle-ai:codegraph-guidance -->
## Code Index Notes (fixture)

Query the code index before broad file searches.
Check that the index folder exists in the project root first.
<!-- /gentle-ai:codegraph-guidance -->

<!-- gentle-ai:agent-routing -->
## Agent Routing (fixture)

Send lookups to a reader agent and edits to a writer agent.

<!-- gentle-ai:remote-authorization -->
## Remote Access Notes (fixture)

Ask before touching a remote host. Local permission is not remote permission.
<!-- /gentle-ai:remote-authorization -->
<!-- /gentle-ai:agent-routing -->
