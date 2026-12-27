# Isolation

What a job can reach, and what is left of it.

- Every job gets a VM of its own, cloned from the golden image. The VM is
  destroyed when the job ends, fails, is cancelled or reaches the time limit,
  and when carcer stops. VMs that a crash left behind are destroyed at the next
  start.
- A guest can open connections to the public internet on ports 80 and 443, and
  ask two public DNS resolvers. It cannot open one to the Mac, to private,
  link-local or shared address ranges (which include Tailscale's), to a network
  the Mac was on when the VM started, or to the networks listed in
  `closed_networks`. Nothing outside can open a connection to
  the guest.
- No directory, clipboard or audio device of the Mac is shared with a guest.
- A guest receives a configuration that registers one runner for one job. The
  GitHub App's key stays on the Mac.
- carcer destroys only VMs whose name starts with `carcer-job-`. No other VM may
  use that prefix.

## What it does not cover

- Traffic to the public internet leaves through the Mac's connection. If a VPN
  on the Mac routes it, it leaves from the VPN's address, and services that trust
  that address will trust the guest. List such services in `closed_networks`, or
  do not run carcer while the VPN is connected.
- Secrets that a workflow gives to its job are as exposed to the job's
  dependencies as on any other runner.
- A flaw in macOS's virtualization that lets a guest out. Run carcer as an
  account that cannot read anything of value, so that such a flaw is not enough.
