# Write carcer in Go

Status: Accepted

## Context

GitHub hands out jobs to runner scale sets through a service without a
documented protocol. Its only official client is a Go library, in public
preview.

## Decision

carcer is written in Go and uses that library.

## Alternatives considered

- Rust, with a client of our own. Every change GitHub makes to an undocumented
  protocol would have to be found and followed by hand.
- Registering runners through the documented API and polling for queued jobs.
  A runner registered that way takes any job with its label, so carcer could not
  refuse one before it is assigned.

## Consequences

- Changes to the service arrive as updates of a dependency.
