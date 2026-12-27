# carcer

Disposable macOS VMs that run your GitHub Actions release jobs on a Mac you also work on.

> [!WARNING]
> carcer has not run a job from GitHub yet. See [what has been
> tried](#what-has-been-tried) before you trust it with yours.

```yaml
# .github/workflows/release.yml
jobs:
  build:
    runs-on: ${{ vars.MACOS_RUNNER || 'macos-latest' }}
```

Set the variable `MACOS_RUNNER` to `carcer`, and the macOS jobs of your releases
run on your Mac, each in a VM of its own that is gone when the job ends. Delete
the variable, and new jobs go back to GitHub's runners.

## Why

GitHub's macOS runners are often in short supply, and a release waits for them.
A self-hosted runner does not wait, but GitHub [advises against
one](https://docs.github.com/en/actions/reference/security/secure-use#hardening-for-self-hosted-runners)
for a public repository, where any pull request could run code on it.

carcer takes only jobs that a maintainer started: releases and workflows run by
hand. The rules are in a file on your Mac, so a wrong setting at GitHub does not
let a pull request in:

```console
$ carcer admit https://github.com/octo-org/octo-repo/actions/runs/101
admitted
$ carcer admit https://github.com/octo-org/octo-repo/actions/runs/102
carcer: refused: the code comes from "stranger/octo-repo", not from octo-org/octo-repo
```

A job it does take is still treated as hostile, since a dependency may be. The
guest reaches the public internet but neither your Mac nor your network.
[Admission](docs/spec/admission.md) and [isolation](docs/spec/isolation.md) say
exactly what is promised, and what is not.

## What has been tried

| Part | State |
| --- | --- |
| Judging runs | Run against real workflow runs on GitHub |
| Network rules | Probed from guests on a Mac with macOS 27, next to a guest without the rules: the Mac, its router and its Tailscale network answered only the latter. Not tried while a VPN carries the Mac's traffic |
| Creating, driving and destroying VMs | Two at a time on that Mac, and once after carcer was killed: its VM runs on until carcer starts again, which destroys it |
| Holding back a job that was not admitted | On that Mac, with a script in place of the Actions runner |
| Receiving jobs from GitHub | Tested against a stand-in; never connected |
| Running a job from GitHub in a VM | **Never** |
| Running without anyone logged in to the Mac | **Never** |

## Setting it up

There is no release yet; build it with `go build ./cmd/carcer`. You need an
Apple silicon Mac with macOS 26 or newer, [Tart](https://github.com/openai/tart)
and [Softnet](https://github.com/openai/softnet), which has to be able to start
as root.

1. **An account of its own.** Run carcer as a separate, non-admin macOS account
   that cannot read your home directory. If a guest ever breaks out, that account
   is what it gets.
2. **A golden image.** A Tart VM with the [guest
   agent](https://github.com/openai/tart-guest-agent), the [Actions
   runner](https://github.com/actions/runner) unpacked in `~/actions-runner`, and
   `sudo` without a password, plus whatever your builds need. Never put a
   credential in it. GitHub stops giving jobs to runners that are too old, so
   renew the image regularly.
3. **A GitHub App**, installed on your organization, with the organization
   permission _Self-hosted runners: read and write_ and the repository permission
   _Actions: read_. Give it nothing else.
4. **A runner group** that allows your public repositories and lists only those
   that need it.
5. **[The configuration](docs/spec/configuration.md)**, then:

   ```console
   $ carcer check
   the configuration is valid
   $ carcer serve
   ```

Repositories of a personal account are not supported: registering a runner there
takes a permission that also allows changing and deleting the repository.

## Development

Enter the development shell with `nix develop` (or copy `.envrc.sample` to
`.envrc` and `direnv allow`), then:

```sh
just fmt   # format every source
just ci    # everything CI runs: format check, lint, tests, build
```

The design lives in [docs/concept.md](docs/concept.md), the decisions behind it
in [docs/adr/](docs/adr/), and the behaviour it promises in
[docs/spec/](docs/spec/).

## License

MIT. See [LICENSE](LICENSE).
