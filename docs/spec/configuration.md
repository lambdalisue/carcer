# Configuration

carcer reads `~/.config/carcer/config.toml`, or the file given with `-config`.
A setting it does not know, or a value that would weaken a rule, stops it from
starting.

```toml
label       = "carcer"         # what workflows write in runs-on
actors      = ["octocat"]      # accounts whose runs are admitted
job_timeout = "90m"            # from the creation of the VM to its destruction

[app]
client_id        = "Iv23..."
private_key_file = "app.pem"   # relative to this file; only its owner may read it

[vm]
golden          = "carcer-golden"
max             = 2            # macOS runs at most two macOS guests
cpus            = 6
memory_mb       = 16384
tart            = "tart"       # the tart command
closed_networks = []           # IPv4 networks closed to guests, besides the private ones

[[owner]]                      # one per organization
name            = "octo-org"
installation_id = 12345
runner_group    = "Default"
repositories    = ["octo-repo"]

[[workflow]]                   # one per workflow file and event
event = "release"
path  = ".github/workflows/release.yml"
ref   = "v*"

[[workflow]]
event = "workflow_dispatch"
path  = ".github/workflows/native.yml"
```

`label`, `job_timeout`, `runner_group` and everything in `[vm]` but `golden` may
be left out; the values above, apart from the names, are the defaults.

`event` is `release` or `workflow_dispatch`. `ref` is a pattern for the tag or
branch, in which `*` does not match `/`. It is required for `release`; without it
any branch or tag is allowed.

A `[[workflow]]` applies to every repository listed.
