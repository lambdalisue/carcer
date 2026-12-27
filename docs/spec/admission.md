# Admission

Which jobs carcer runs, and what happens to the others.

- A job runs only when its repository, the event, the workflow file, the branch
  or tag, and both the person who started the run and the person who started the
  current attempt are allowed by the configuration. Everything not allowed is
  refused.
- The code of the run must come from the repository itself. A run from a fork is
  refused even when the fork's owner is an allowed person.
- What GitHub's API says about the run counts, not what the job claims. When
  GitHub cannot be asked, the job is refused.
- A refused job is not failed. It stays queued at GitHub until it is cancelled
  or expires there. If a VM has already received it, the VM is destroyed and the
  job fails before its first step.
- Every decision is logged with the repository, the run and, for a refusal, the
  reason.
- `carcer admit <run URL>` answers for a public run without running anything,
  and needs no credentials.

carcer judges who started a run and which workflow it is. It does not inspect
what the workflow then downloads.
