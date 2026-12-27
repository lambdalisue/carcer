#!/bin/bash
# Runs inside the guest: takes one runner configuration on stdin and serves one
# job with it. The job waits until the host has said which run it may be.
set -euo pipefail
umask 077

IFS= read -r jit
dir="$HOME/.carcer"
mkdir -p "$dir"

cat >"$dir/job-started.sh" <<'HOOK'
#!/bin/bash
# The runner's worker calls this before any step of the job. Failing is not
# enough to refuse a job: the worker still runs its steps marked always(), and it
# does so too when the job's own time limit cuts this script off. So the worker
# is stopped while the verdict is out, and killed when it is not for this run.
worker=$PPID
kill -STOP "$worker" || exit 1
verdict="$HOME/.carcer/verdict"
until [[ -f "$verdict" ]]; do
  kill -0 "$worker" 2>/dev/null || exit 1
  sleep 0.2
done
if [[ "$(<"$verdict")" == "${GITHUB_RUN_ID:-none}" ]]; then
  kill -CONT "$worker"
  exit 0
fi
kill -KILL "$worker"
exit 1
HOOK
chmod 700 "$dir/job-started.sh"

# Tart's guest agent leaves /sbin out.
export PATH="$PATH:/sbin"

cd "$HOME/actions-runner"
export ACTIONS_RUNNER_HOOK_JOB_STARTED="$dir/job-started.sh"
ACTIONS_RUNNER_INPUT_JITCONFIG="$jit" exec ./run.sh
