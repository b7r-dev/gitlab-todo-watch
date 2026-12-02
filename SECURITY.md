# Security

## Supported versions

Security fixes are made against the latest release.

## Reporting a vulnerability

Please do not open a public issue for a security problem. Use GitHub's private
vulnerability reporting for this repository:

<https://github.com/b7r-dev/gitlab-todo-watch/security/advisories/new>

Include a description, reproduction steps, and the affected version. We will
acknowledge the report as soon as possible and coordinate disclosure.

## Token handling

The watcher stores its GitLab token in
`~/.config/gitlab-todo-watch/config.json` with `0600` permissions. The token is
sent only to the configured GitLab host in an `Authorization: Bearer` header.
It is never written to logs or included in release artifacts.
