# Let the host decide which jobs run

Status: Accepted

## Context

A workflow asks for a runner by its label. In a pull request the workflow is
the author's own copy, so any label and any condition in it can be changed.
GitHub offers settings against this, such as approval for outside contributors
and runner groups, but they are spread over organizations and repositories, and
a wrong one looks the same as a right one.

## Decision

The rules live in a file on the Mac. carcer looks every run up at GitHub and
takes a job only when the file admits its run. A run that cannot be looked up is
refused.

A VM's runner is held before the first step of the job it received until the
host admits that job too, because GitHub may give a runner another job than the
one it was started for.

## Alternatives considered

- Rely on GitHub's settings. One mistake among many settings would let a
  stranger's code onto the Mac, and nothing would show it.
- Relay jobs through a private repository, so that no public one has a runner.
  Logs, re-runs and checks would no longer be where contributors expect them,
  and the relay would add settings of its own to get wrong.

## Consequences

- A mistake in GitHub's settings can leave a job waiting, but does not admit one.
- Allowing another repository takes a change on the Mac.
