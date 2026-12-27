# carcer

Disposable macOS VMs that run your GitHub Actions release jobs on a Mac you also work on.


## How it is built

- **Test first.** Red → green → refactor. Write the failing test before the
  code that makes it pass.
- **Each layer holds one thing.** Put a fact in the one layer that owns it,
  and nowhere else.

  | Layer | Holds |
  | --- | --- |
  | `docs/concept.md` | what this is and for whom |
  | `docs/adr/` | one decision and why it was made |
  | `docs/spec/` | the behaviour users and other components can rely on |
  | Tests | the details that pin the behaviour down: rules, boundaries, tables |
  | Code | how it is done |
  | Commits | why a change was made |
  | Comments | why it is not done another way |

  Before writing, fixing or reviewing a record, read `docs/adr/README.md`;
  before writing, fixing or reviewing a spec, read `docs/spec/README.md`.
  Follow their writing order.
- **Dependencies are current.** Before adding or bumping one, look up its
  latest release in the registry. Do not copy a version from memory or from
  another repository.
- **Refuse when in doubt.** Code that decides what may run returns a refusal for
  every case it does not recognize, and a test names that case.
- **Claim only what has run.** README's table says what has been exercised on a
  real Mac and what only against a stand-in; keep it true.

## Quality gate

Run `just ci` before reporting a change as done. CI runs the same recipe.

## Layout

| Path | What lives there |
| --- | --- |
| `cmd/carcer/` | the command line and the connection to GitHub |
| `internal/policy/` | decides which runs are admitted |
| `internal/dispatch/` | turns GitHub's messages into VMs, within the limit |
| `internal/tart/` | drives VMs; `guest/` holds the scripts that run inside them, `testdata/tart` the stand-in |
| `internal/github/`, `internal/config/` | looking runs up; reading the configuration |
| `docs/` | concept, ADRs, specs, references |

## Language

- README, docs and commit messages: English
- Code comments, log and error messages: English

## Commits

Scoped Commits:

```
<scope>: <description>

<why this change is needed>
```

- The scope names where the change is, from the table below. Several scopes
  are joined with `, `; a change across the whole tree uses `treewide`.
- The description starts in lower case, has no trailing period, and stays
  within 72 characters.
- The body explains why. The code shows how; the tests show what.
- A release commit is `release: vX.Y.Z`.
- A breaking change says so in the body and carries a `BREAKING CHANGE:`
  trailer.

| Scope | Covers |
| --- | --- |
| `policy`, `dispatch`, `tart`, `github`, `config` | the package of that name |
| `carcer` | `cmd/carcer/` |
| `docs` | `docs/concept.md`, `README.md`, `AGENTS.md` |
| `adr` | `docs/adr/` |
| `spec` | `docs/spec/` |
| `ci` | `.github/` |
| `nix` | `flake.nix`, `flake.lock` |
| `deps` | dependency updates |

Add a row when a new area appears.
