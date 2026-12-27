# Run guests with Tart and Softnet

Status: Accepted

## Context

With the network macOS gives a guest by default, the guest reaches services on
the Mac and on the local network. A firewall inside the guest does not help: a
job can become root there.

## Decision

Guests are Tart VMs whose network goes through Softnet, a filter that runs
outside the guest.

## Alternatives considered

- lume, which vitro uses. It offers the default network or a bridge to the local
  one, and no filter for either.
- Rules for the Mac's own packet filter. They apply to the whole Mac, are shared
  with VPN software that rewrites them, and stay behind when carcer is gone.

## Consequences

- Softnet needs macOS 26 or newer and root privileges to start.
- Tart and Softnet are under the Functional Source License, so carcer uses them
  as installed programs and does not ship them.
