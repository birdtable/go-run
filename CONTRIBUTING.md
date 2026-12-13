# Contributing

Issues and pull requests are welcome. For a bug, open an issue with the go-run version, the Go version
(`go version`), the system and the shortest program that shows it. For a feature, say what you are trying
to do, not only the API you want.

## Running the checks

The tools are pinned in `tools/` and built by `go tool` on first use, so nothing is installed on your
machine but Go.

```sh
git clone https://github.com/birdtable/go-run && cd go-run
go tool -modfile=tools/task.mod task hooks      # arms the clone's push check
go tool -modfile=tools/task.mod task check      # format, vet, lint, tests, security scans, API check
```

`task pre-commit` is a quick set to run by hand. `task --list` shows the rest.

`task hooks` installs the hooks of `origin/main` into the clone's git dir, with the hatch that `origin/main`'s `tools/hatch.mod` pins, and points `core.hooksPath` there. A branch you check out can't change what runs at a push. When main moves a hook or the pin, a push is refused until you run `task hooks` again. `task hooks-armed` checks the install. A test keeps `hooks/` to `pre-push`, and `pre-push-tier` until it is deleted; `pre-push` is hatch's shim byte for byte: it runs the hatch that `tools/hatch.mod` pins, so what a push checks changes by moving the pin.

A push runs the leak check and then gofmt, and no test: the leak check reads what the push adds for changed hooks, text that must stay private and secrets. It needs the `GRAGAS_NAMES_FILE` variable, the path of a list of private names (one regular expression a line) kept outside the work tree, and is refused without it. CI runs the tests on Linux, macOS and Windows, and the other checks on Linux. A daily run on main adds arm64 and Intel runners, repeated tests, fuzzing and govulncheck. `task pre-push` runs the same two checks by hand.

## Commits and pull requests

- One change to a pull request, with the tests that hold it.
- Say in the commit message what changed and why, in the imperative: "Refuse a link at the log's folder".
- A change a user can see adds a file to `.changes/unreleased/` (`changie new` makes one).
- A change to the exported API says so in the pull request, and `task api` must pass.
- A change has to pass CI on all three systems. `task check` runs the checks on yours.
