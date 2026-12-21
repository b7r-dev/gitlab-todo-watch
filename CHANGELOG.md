# Changelog

All notable changes to this project are documented here.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.2.1] - 2026-12-21

### Fixed

- Keep keyboard navigation in project-grouped mode aligned with the displayed
  grouped order instead of the original ungrouped order.

## [0.2.0] - 2026-12-07

### Added

- Toggle grouping the to-do list by project with `p`. Group-level to-dos fall
  under their group path, and to-dos with no project land in an "Other" group.
  Group headers show per-project counts; filtering, refresh, and mark-as-done
  work within the grouped view.
- Show only the short target reference (`!42` / `#7`) in grouped rows, since
  the project path is already in the group header.

### Changed

- Long to-do titles now wrap in the list and details pane instead of being cut
  off. List titles are capped at three lines (two in the details pane), with an
  ellipsis when longer.
- Page up/down moves by rendered screen lines, so wrapped rows are not skipped.

## [0.1.2] - 2026-12-03

### Fixed

- Import glab configs where glab leaves a token on a null-tagged YAML node
  (`token: !!null <value>`), which typed YAML decoding discarded.
- Detect glab OAuth-only configs and request a personal access token with a
  clear explanation instead of silently skipping the host or reusing glab's
  rotating OAuth session.
- Report glab hosts whose token is missing from the config, such as when the
  token lives only in the OS keyring.

## [0.1.1] - 2026-12-03

### Added

- Scrollable details modal for the selected to-do, opened with `enter`.
- Markdown rendering for descriptions and notes, with metadata, reference,
  URL, author, state, and timestamps.
- Modal scrolling with `j`/`k`, arrow keys, page keys, and `g`/`G`, plus a
  scroll-position indicator.
- `o` opens the selected item in a browser from the modal.

### Changed

- `enter` now opens the details modal instead of opening a browser. Browser
  opening is still available with `o`.
- Updated help text and status hints for the new details behaviour.
- Added Glamour for terminal Markdown rendering.

## [0.1.0] - 2026-12-02

### Added

- Initial release.
- Direct GitLab REST API client; the `glab` binary is optional at runtime.
- First-run setup that can import credentials from glab's config or accept a
  GitLab host and token interactively.
- Private config storage at `~/.config/gitlab-todo-watch/config.json` with
  owner-only permissions.
- TUI with filtering, refresh, mark-as-done, and browser opening.
- Concurrent pagination for large to-do lists.
- Plain-text output when stdout is not a terminal.
- Cross-platform release builds for Linux, macOS, and Windows.

[Unreleased]: https://github.com/b7r-dev/gitlab-todo-watch/compare/v0.2.1...HEAD
[0.2.1]: https://github.com/b7r-dev/gitlab-todo-watch/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/b7r-dev/gitlab-todo-watch/compare/v0.1.2...v0.2.0
[0.1.2]: https://github.com/b7r-dev/gitlab-todo-watch/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/b7r-dev/gitlab-todo-watch/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/b7r-dev/gitlab-todo-watch/releases/tag/v0.1.0
