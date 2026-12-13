# Changelog

## [Unreleased]

## [0.0.2] - 2026-12-13

### Added

- `entertainment-areas list`, `get` and `stop` to inspect entertainment areas
  and stop an active stream.

## [0.0.1] - 2026-12-09

### Added

- Local Hue bridge discovery and private pairing.
- Named light, room, zone, group, scene and motion-aware-zone controls; groups
  are named after their room, zone or Home.
- Several lights, rooms, zones or groups per `get` or `set`, all resolved before
  anything is written, switched with valueless `--on` and `--off` flags.
- Human-readable state and scene locations, with a stable-ID JSON agent interface.
- Shell completion and safe agent skill installation, updates and removal.
- Multi-platform release archives, Homebrew and Scoop distribution, and Linux packages.
- Release version, commit and build date through `hue-cli --version`.
- Passive Hue SSE event listening with named human output and lossless JSONL
  records through `hue-cli events` and `hue-cli agent events`.
