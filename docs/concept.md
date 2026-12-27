# Concept

This document describes what carcer is for and the ideas every design decision
rests on. It is rewritten in place as the concept evolves; decisions built on
it are recorded as ADRs.

## What it is

A daemon that turns a Mac somebody works on into a GitHub Actions runner for
that person's own release jobs. Each job gets a macOS VM of its own, which is
destroyed when the job ends.

In Latin, _carcer_ is a prison, and its plural _carceres_ the starting gates of
a chariot race: a runner is held in a closed stall and let out once.

## Who it is for

Maintainers of open-source projects whose releases wait for, or never get, a
GitHub-hosted macOS runner, and whose only spare Mac is the one on their desk.

## Principles

- **The Mac matters more than the job.** The host holds its owner's work. When
  carcer cannot tell whether a job is allowed, the job does not run.
- **The host decides.** What may run is written in a file on the Mac. A mistake
  in GitHub's settings may leave a job waiting; it must not let one in.
- **Only what a maintainer started.** Jobs come from events that take write
  access to raise. A pull request never reaches the Mac.
- **Assume the job is hostile anyway.** A dependency can be compromised, so a
  guest reaches neither the host nor the local network, and nothing it writes
  outlives it.
- **Credentials stay on the host.** A guest receives a configuration that
  registers one runner for one job, and nothing else.
- **Claim only what has run.** What has been exercised on a real Mac is stated
  apart from what has only been tested against stand-ins.

## What it does not do

- Run pull requests, or serve as a general runner fleet.
- Provide Linux or Windows runners; GitHub's have no shortage.
- Protect a release from its own dependencies. A job that is given a signing key
  can leak it here exactly as it can on GitHub's runners.
