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
# The runner calls this before any step of the job. A failure ends the job.
verdict="$HOME/.carcer/verdict"
for ((i = 0; i < ${CARCER_VERDICT_TIMEOUT:-180}; i++)); do
  if [[ -f "$verdict" ]]; then
    if [[ "$(<"$verdict")" == "${GITHUB_RUN_ID:-none}" ]]; then
      exit 0
    fi
    echo "carcer: this Mac was asked to run another job" >&2
    exit 1
  fi
  sleep 1
done
echo "carcer: the host did not admit this job" >&2
exit 1
HOOK
chmod 700 "$dir/job-started.sh"

cd "$HOME/actions-runner"
export ACTIONS_RUNNER_HOOK_JOB_STARTED="$dir/job-started.sh"
ACTIONS_RUNNER_INPUT_JITCONFIG="$jit" exec ./run.sh
