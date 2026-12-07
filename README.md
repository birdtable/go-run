<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/mark/go-run-banner-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/mark/go-run-banner-light.svg">
    <img src="docs/mark/go-run-banner-light.svg" width="267" alt="go-run">
  </picture>
</p>

# go-run

Give your CLI clear exit codes, a journal of what it changed and logs without secrets.

[![Latest release](https://img.shields.io/github/v/release/birdtable/go-run)](https://github.com/birdtable/go-run/releases)
[![Go reference](https://pkg.go.dev/badge/github.com/birdtable/go-run.svg)](https://pkg.go.dev/github.com/birdtable/go-run)
[![Licence](https://img.shields.io/github/license/birdtable/go-run)](LICENSE)

## Features

- Hide secrets you know, even in base64, in another case or broken up by invisible characters.
- Catch secrets you don't know, by their shape, in logs and tool output.
- Keep a journal of every run that changed something, one JSON line per update.
- List the ways your command can end once, each with its message, exit code and next step.
- Say which build is running: version, commit and Go version.

## Install

```sh
go get github.com/birdtable/go-run/runlog
```

The other packages come with the same module. You need Go 1.27.4 or later.

## Quick start

Record a run in a journal you can read with `tail`, then read it back:

```go
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/birdtable/go-run/runlog"
)

func main() {
	dir, err := os.MkdirTemp("", "run-example-")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)

	log := runlog.Log{Path: filepath.Join(dir, "runs.jsonl")}
	h, err := log.Begin([]string{"app", "sync"}, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	h.Change("copy two files")
	if err := h.Finish(0, "done", "two files copied"); err != nil {
		fmt.Println(err)
		return
	}
	runs, err := log.Read(context.Background())
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(runs[0].Outcome, runs[0].Summary)
	// Output: done two files copied
}
```

Keep a secret out of what you print:

```go
secrets := redact.NewSet(0)
if err := secrets.Add("correct-horse-battery"); err != nil {
	fmt.Println(err)
	return
}
fmt.Println(secrets.String("password: correct-horse-battery"))
fmt.Println(secrets.String("PASSWORD: CORRECT-HORSE-BATTERY"))
```

```text
password: ***
PASSWORD: ***
```

## Packages

| Package | What it does |
|---|---|
| [`exit`](https://pkg.go.dev/github.com/birdtable/go-run/exit) | A checked table of the ways a command can end. |
| [`redact`](https://pkg.go.dev/github.com/birdtable/go-run/redact) | Takes the secrets you register out of text and streams. |
| [`redact/shape`](https://pkg.go.dev/github.com/birdtable/go-run/redact/shape) | Takes out what looks like a secret. |
| [`runlog`](https://pkg.go.dev/github.com/birdtable/go-run/runlog) | An append-only journal of your program's runs. |
| [`version`](https://pkg.go.dev/github.com/birdtable/go-run/version) | Which build your program is. |

`runlog` writes its files with [go-files](https://github.com/birdtable/go-files) and `version` uses
[golang.org/x/mod](https://pkg.go.dev/golang.org/x/mod). Only go-run's own tests use
[go-testkit](https://github.com/birdtable/go-testkit) and [golang.org/x/sys](https://pkg.go.dev/golang.org/x/sys).

## Platforms

go-run is tested on Linux, macOS (arm64) and Windows. On Windows, `runlog` can't set file permissions:
leave `Perm` and `DirPerm` unset there.

## Compared with

- [**`log/slog`**](https://pkg.go.dev/log/slog): for everyday logging. `runlog` is only for the record of what a run changed.
- [**gitleaks**](https://github.com/gitleaks/gitleaks): scans repositories for secrets. `redact/shape` hides them in text as your program runs.
- [**go-version**](https://github.com/hashicorp/go-version): parses and compares versions. `version` only tells you which build you're running.
- **`os.Exit` and a few constants:** enough if your command only succeeds or fails.

## Status

go-run is v0, so the API may still change between minor versions. Every change is listed in the
[CHANGELOG](CHANGELOG.md) and on the [releases page](https://github.com/birdtable/go-run/releases).

## Docs

- [API reference](https://pkg.go.dev/github.com/birdtable/go-run)
- [Contributing](CONTRIBUTING.md)
- [Reporting a security problem](SECURITY.md): please don't open a public issue.

## License

[Apache-2.0](LICENSE). See also [NOTICE](NOTICE).
