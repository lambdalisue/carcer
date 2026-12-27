# Admit only events that need write access

Status: Accepted

## Context

Most jobs of a public repository come from pull requests, which anybody can
open. The jobs that suffer from the shortage of macOS runners are releases and
checks started by hand, which only maintainers can start.

## Decision

Only runs of `release` and `workflow_dispatch` can be admitted. The
configuration chooses among them and cannot add another event.

## Alternatives considered

- Admit pull requests after an approval. Reading a change does not reveal
  everything it does, and the Mac holds its owner's work.
- Let the configuration name any event. The one setting that must never be
  wrong would then be the easiest to change.

## Consequences

- Pull requests keep using GitHub's runners.
- A workflow started by hand that checks out somebody else's code brings that
  code in; the event says who started it, not what it fetches.
