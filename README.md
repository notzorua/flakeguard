# flakeguard

Checks whether the GitHub accounts whose code your flake executes at build time have changed hands.

```
$ flakeguard

BLOCKED

x some-tool  github:vasya/tool
   account vasya was created 2026-07-01, but the pin references a commit from 2024-03-11
   this name changed hands: do not update this input until you have
   verified it manually
```

## Why

A line like `inputs.foo.url = "github:someone/foo"` means that on every build
Nix downloads someone else's code and runs it. A typical NixOS configuration
accumulates 10-30 such repositories once transitive inputs are counted.

GitHub lets people rename their account, and the old name is **released** when
they do. Anyone can then claim it and create a repository under the same name.
This is called repojacking, and GitHub's protection against it has been
bypassed at least four times.

## What flakeguard does NOT solve, and why that matters

`flake.lock` stores a `narHash` for every input: a checksum of its contents.
Nix verifies it. **While the lock file is untouched, code cannot be
substituted** — the hash will not match and the build fails.

This deserves saying plainly, because descriptions of "flake.lock auditing"
tend to skip over it. Nix protects you better than it first appears.

The window opens at exactly one moment: `nix flake update`. That is when Nix
fetches fresh code, computes a **new** hash, and overwrites the old one. There
is nothing to verify against at that point — trust is extended in advance to
whatever sits at the address right now.

And this is all Nix tells you about it:

```
- Updated input 'some-tool':
    'github:vasya/tool/abc123' (2024-03-11)
  -> 'github:vasya/tool/def456' (2026-07-28)
```

Not a word about the account having changed owner in the meantime.

**So flakeguard is not a lock file audit. It is a check on the update, before
you accept it.**

## Rules

There are deliberately few. A tool that emits two dozen warnings on a healthy
config gets switched off within a week, and then it protects nobody.

| Rule | Level | Meaning |
|---|---|---|
| `owner_reborn` | critical | The owner's account was created **after** the commit you pin. Physically impossible, so the name changed hands. |
| `repo_gone` | critical | The repository is gone: deleted or made private. The namespace is free to claim. |
| `owner_gone` | critical | The repository responds but the owner account does not exist. |
| `moved` | warn | The repository was renamed. The old address is unclaimed right now: repin before someone else takes it. |
| `archived` | warn | Archived by its author: no more security updates will land. |
| `stale` | info | The pin has not moved in a long time. |

`owner_reborn` is the one that matters. The rest are useful, but that rule is
what actually catches the attack.

## Forge coverage

Coverage is uneven, and the tool says so rather than letting a quiet run pass
for a thorough one.

| | GitHub | GitLab | SourceHut | git+https |
|---|:---:|:---:|:---:|:---:|
| `repo_gone` | yes | yes | yes | yes |
| `moved` | yes | yes | — | — |
| `archived` | yes | yes | — | — |
| `stale` | yes | yes | yes | yes |
| `owner_gone` | yes | with token | — | — |
| **`owner_reborn`** | **yes** | **with token** | **—** | **—** |

The gaps are not oversights, they are what each forge publishes.

**GitHub** puts account creation dates behind no authentication at all, which
is the single fact `owner_reborn` rests on: nobody can have pushed a commit
from an account that did not exist yet.

**GitLab** serves project metadata publicly, so renames and archival work
unauthenticated. Account creation dates are a different story — the
single-user endpoint requires a signed-in request, and the public list
endpoint returns a trimmed set of fields without `created_at`. Set
`GITLAB_TOKEN` and the flagship rule works there too.

**SourceHut** keeps its metadata behind a GraphQL API that wants a personal
token for every call, and publishes no account creation date at any tier.
Demanding a token to answer "does this URL still resolve" is a bad trade, so
this provider does one HTTP `HEAD` and reports existence only. That still
covers the precondition for a hijack — a freed namespace — without claiming
more than it knows.

**Plain git remotes** (`git+https://`) have no forge behind them at all: no
account, no rename history, no archival flag. What they do have is
`git ls-remote`, which needs no API and no token, and answers the one question
that still matters — does this remote still exist.

Note what is deliberately absent: flakeguard does not report whether the pinned
revision is still present. `git ls-remote` lists ref tips only, so a perfectly
healthy commit a few deep in a branch's history simply is not in the output.
Treating that absence as evidence would fire on nearly every input.

One security note, since the URL comes from a file a pull request can edit:
git's `ext::` transport executes a shell command by design, so
`ext::sh -c whoami` is a valid remote as far as git is concerned. Only `http`
and `https` are accepted; everything else is refused before it reaches the git
binary.

Runs against a partly-covered forge print a `reduced coverage` note. A silent
pass over an input nobody could check reads exactly like a pass over one that
was checked and cleared, and those are different claims.

## Install

```bash
nix run github:notzorua/flakeguard          # one-off
nix profile install github:notzorua/flakeguard
```

Or from source. There are no external dependencies, only the Go standard
library:

```bash
go build -o flakeguard .
```

## Token

Without a token GitHub allows 60 requests per hour per IP, which is not
enough. With one, 5000.

```bash
export GITHUB_TOKEN=$(gh auth token)
```

flakeguard also tries `gh auth token` itself when the variable is unset.

For GitLab, set `GITLAB_TOKEN` (or run in CI, where `CI_JOB_TOKEN` is picked
up automatically) to enable the owner-age rules. Without it GitLab inputs are
still checked for deletion, renames and archival.

Self-hosted instances are supported through `GITHUB_API_URL`, `GITLAB_API_URL`
and `SOURCEHUT_URL`.

Responses are cached for 24 hours under `~/.cache/flakeguard`.

## Usage

```bash
flakeguard                                    # check ./flake.lock
flakeguard /path/to/config                    # or the directory holding it
flakeguard --diff flake.lock.bak flake.lock   # only inputs that changed
flakeguard --json --strict                    # for CI
```

| Flag | |
|---|---|
| `--diff FILE` | check only what changed relative to `FILE` |
| `--full-every N` | in `--diff` mode, escalate to a full scan every N days (default 7, 0 disables) |
| `--strict` | treat `warn` as a failure, not just `critical` |
| `--allow a,b` | skip these inputs |
| `--stale-days N` | threshold for `stale` (0 disables) |
| `-v` | print a report even when everything is clean |
| `--json` | machine-readable output |

Exit codes: `0` clean, `1` the tool failed, `2` a problem was found.

## Why `--diff` is not enough on its own

Diff mode only looks at inputs that moved. That is correct as far as narHash
goes, but it inverts the risk: **an input that stops moving is never looked at
again**, and a pin nobody touches is precisely the one whose owner has had time
to rename the account out from under it.

A real example. A config pinning `github:edolstra/flake-compat` still resolves
today, because GitHub redirects to `NixOS/flake-compat` after the transfer. A
full scan flags it. A `--diff` scan never will, because that input has not
moved in months and never will again.

So `--diff` escalates to a full scan every `--full-every` days (7 by default),
recording the timestamp under `~/.cache/flakeguard/last-full-run`. A corrupt or
missing marker counts as "never": an extra scan is cheap, a skipped one is not.

## Wiring it into a NixOS rebuild

The point is to sit between the update and the build:

```bash
nixupd() {
  local dir=~/nixos-configuration
  cp "$dir/flake.lock" "$dir/flake.lock.bak"

  # Without this check a failed update leaves the lock file unchanged,
  # flakeguard has nothing to compare, and the old system gets rebuilt.
  if ! nix flake update --flake "$dir"; then
    mv "$dir/flake.lock.bak" "$dir/flake.lock"
    echo "nix flake update failed, nothing was built." >&2
    return 1
  fi

  flakeguard --diff "$dir/flake.lock.bak" "$dir/flake.lock"
  local rc=$?
  if (( rc != 0 )); then
    mv "$dir/flake.lock.bak" "$dir/flake.lock"
    if (( rc == 2 )); then
      echo "flakeguard found a problem, update rolled back." >&2
    else
      echo "flakeguard could not finish the check, update rolled back." >&2
    fi
    return 1
  fi

  rm "$dir/flake.lock.bak"
  git -C "$dir" add -A
  nixos-rebuild switch --flake "$dir"
}
```

Note that it never asks for confirmation. A `continue? [y/N]` prompt gets
answered on autopilot, especially at 1am. If a finding is serious enough to
mention, it is serious enough to simply stop on. Deliberate overrides go
through `--allow`.

## In CI

```yaml
- uses: actions/checkout@v4
- run: nix run github:notzorua/flakeguard -- --strict
  env:
    GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
```

Most useful alongside automated dependency updates: a bot opens the PR,
flakeguard blocks it if an input now resolves to a hijacked address.

## Limitations

- `github`, `gitlab`, `sourcehut` and `git+https` inputs are checked, with the
  coverage differences listed above. Everything else (tarballs, path inputs)
  is listed explicitly as unchecked rather than silently passed over.
- If the network or the API is unavailable, flakeguard exits `1`, not `0`.
  Silently skipping a security check is worse than failing loudly.
- `moved` fires on benign renames too. That is deliberate: after a rename the
  old address really is unclaimed.

## License

MIT
