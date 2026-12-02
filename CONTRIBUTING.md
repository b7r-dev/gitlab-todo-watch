# Contributing

Thanks for taking a look at `gitlab-todo-watch`.

## Development

Requirements: Go 1.24 or newer.

```sh
go build ./...
go test ./...
go test -race ./...
go vet ./...
```

Format code with `gofmt -w .` before opening a pull request.

## Pull requests

- Keep changes focused and include tests for behavior changes.
- Describe user-visible changes in the PR body.
- CI must pass on Linux, macOS, and Windows builds before merge.
- By contributing, you agree that your contribution is licensed under the
  project's MIT license.

## Releases

Releases are maintained by B7R LLC and are created from signed-off, passing
tags. See the "Releases" section of the README.
