# Fixture native review contract

Local contract for the fixture harness. Sections marked `upstream` below are
copied from the upstream block on every sync.

## Entry rule

Start a review only when the risk tier says so or the user asks.
This local text replaces the upstream wording on purpose.

## Check Contract

Checks follow the harness core. Nothing here starts an extra reviewer.

## Lens selection

Choose lenses by consequence. Local wording, adapted from upstream.

# Review Orchestration Fixture

The parent coordinates one transaction; helpers receive only their own input.

## Atomic lifecycle

Local, shortened lifecycle: status once, start once, stay bound, stop on a stop.

### Lossless Blocking Prompts (MANDATORY)

When a tool returns a menu, show every option exactly as received.

- Keep the original order of the groups.
- Keep every label and its description.
- Never merge two questions into one.

#### Defect Handoff (MANDATORY)

Classify a failure before reporting it. Report only when the tool itself caused it.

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
