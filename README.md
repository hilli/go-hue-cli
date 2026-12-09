# go-hue-cli

A small Philips Hue CLI in Go using Hue API v2. Root commands are for people:
they accept resource names or IDs and complete names in the shell. The
`hue-cli agent` commands are for agents and scripts: exact resource IDs only and
always JSON.

## Install and pair

Requires Go 1.27 or newer and a Hue bridge supporting API v2.

```sh
go install github.com/hilli/go-hue-cli/cmd/hue-cli@latest
# Or build this checkout:
make build

hue-cli discover
# Press the physical bridge link button, then:
hue-cli pair --address 192.168.1.100
hue-cli bridges
```

Discovery uses local mDNS (`_hue._tcp.local`), as in
[heacc-adapter-hue](https://github.com/hilli/heacc-adapter-hue). It does not use a
cloud discovery service. If multicast is unavailable, supply the bridge IP
directly. Pairing is one attempt, not an interactive prompt or polling loop:
if the button has not been pressed, press it and retry.
IPv6 is supported, including `[IPv6]:PORT`; an address must be a literal IP.

Settings, bridge addresses, certificate pins and application keys are stored in
`~/.config/hue-cli/config.json`, independent of `XDG_CONFIG_HOME`. The application
directory must be `0700`, the file `0600`; unsafe permissions or symlinks at either
path are rejected rather than silently used. Writes replace the file atomically.
Keys are never accepted as command-line arguments or printed. Do not copy this
file into version control.

Pair only on a trusted network: initial pairing trusts the HTTPS certificate on
first use, as the bridge uses a private certificate. Every subsequent connection
requires the stored SHA-256 certificate pin; redirects are refused. There is no
insecure flag for normal commands. A changed bridge address or certificate
requires an explicit re-pair with the physical link button. Pairing replaces
saved credentials for that bridge; it does not revoke previous bridge users.

## Control

Address a resource by its name or its Hue ID (UUID). Quote names containing
spaces; non-ASCII names work as-is.

```sh
hue-cli lights list
hue-cli lights get "Entre skohylde"
hue-cli lights set "Entre skohylde" --on true --brightness 45
hue-cli lights set "Bad dør" --on false
hue-cli lights set LIGHT_UUID --on false

hue-cli rooms list
hue-cli rooms get Stue
hue-cli rooms set Stue --on true --brightness 30
hue-cli zones list
hue-cli zones set Upstairs --on false
hue-cli groups list
hue-cli groups get GROUPED_LIGHT_UUID
hue-cli groups set GROUPED_LIGHT_UUID --on true

hue-cli scenes list
hue-cli scenes get Stue/Relax
hue-cli scenes activate Stue/Relax

hue-cli motion-zones list
hue-cli motion-zones get Hallway
hue-cli motion-zones disable Hallway
hue-cli motion-zones enable Hallway
```

Names match exactly first, then case-insensitively. A name matching several
resources is an error listing each candidate's ID; nothing is changed. Scene
names repeat across rooms and zones, so scenes also accept `ROOM/SCENE` (or
`ZONE/SCENE`). Hue `grouped_light` services have no names, so `groups` takes
IDs only; use `rooms` or `zones` by name instead. Add `--json` to any root
command for JSON output.

`groups` exposes Hue `grouped_light` services. `rooms` and `zones` expose their
named containers; `get` includes their `grouped_light` state, and `set` resolves
the container's service ID before sending a single grouped-light update. Empty
or ambiguous group services are errors, never guessed. Scene activation uses
`recall.action=active`. Creating/deleting resources is intentionally out of scope.

Brightness is a finite percentage from 0 through 100. Setting brightness alone
does not implicitly turn a light on; use `--on true` when needed. The bridge
enforces device capabilities and may clamp supported brightness levels.
With multiple paired bridges, add `--bridge BRIDGE_ID`; selection is otherwise
automatic only when exactly one bridge is paired. IDs are scoped to that bridge.

### Motion-aware zones

Motion-aware zones use the bridge's **`motion_area_configuration`** resource,
not the similarly named `zone`, `motion`, or `convenience_area_motion` resources.
Each configuration has a top-level `name`, `enabled`, the `group` (room) it
covers, its `participants` and `health`; listing and reading return these as the
bridge reports them. Enabling/disabling sends only `{"enabled":true}` or `{"enabled":false}`
to `/clip/v2/resource/motion_area_configuration/ID`.

This feature requires compatible hardware/firmware and an existing configuration
created in the Hue app. An empty list means no configurations were returned;
an unsupported endpoint returns an error. This CLI does not create motion-aware
zones, switch individual sensors, or emulate automations locally. See the
[motion area configuration API](https://www.openhue.io/api/openhue-api-1/motion-area-configuration).

## Agents and scripts

`hue-cli agent` mirrors the resource commands but accepts only exact resource
IDs and always prints JSON, so results never depend on name matching:

```sh
hue-cli agent bridges
hue-cli agent lights list
hue-cli agent lights get LIGHT_UUID
hue-cli agent --bridge BRIDGE_ID lights set LIGHT_UUID --on true
hue-cli agent rooms set ROOM_UUID --brightness 30
hue-cli agent scenes activate SCENE_UUID
hue-cli agent motion-zones disable MOTION_AREA_CONFIGURATION_UUID
```

Discovery and pairing stay root commands, because pairing needs a person to
press the bridge link button. Resource lists are arrays sorted by resource ID
(`[]` when empty); `get` returns one resource object with Hue field names and
state. Room/zone `get` adds a `grouped_light` object. Writes return
`{"accepted":true,"id":"...","type":"light"}` with the relevant resource type.
This acknowledges bridge acceptance, **not** physical state convergence; read
state afterward when necessary. Bridge listing and pairing output omit
credentials and pins. Root commands with `--json` produce the same shapes.

Successful data goes only to stdout. Pairing guidance and actionable errors go
to stderr. Failures exit 1 with no success output, including Hue errors inside
HTTP 200 responses. Help, shell scripts and `skill` output remain text.
Requests have a 10-second timeout, are not automatically retried, and never
follow redirects. After an interrupted/failed write, read state before retrying:
the bridge may have applied it even if no acknowledgment reached the CLI.

## Agent skill

Install a small skill that teaches agents the `hue-cli agent` commands:

```sh
hue-cli skill install
```

This installs `~/.agents/skills/hue-cli/SKILL.md`. The bootstrap tells agents to
run `hue-cli skill show`, which prints the guide bundled with the installed
binary, so the instructions match that version. No network or bridge access is
needed. It also installs into these agents' skill directories when their
configuration directories already exist (the `skills` subdirectory may be new):

| Agent | Skills root |
| --- | --- |
| Claude Code | `~/.claude/skills` |
| GitHub Copilot | `~/.copilot/skills` |
| Codex (legacy location) | `~/.codex/skills` |
| Cursor | `~/.cursor/skills` |
| Gemini CLI | `~/.gemini/skills` |
| OpenCode | `$XDG_CONFIG_HOME/opencode/skills`, or `~/.config/opencode/skills` |

```sh
hue-cli skill show
hue-cli skill install -v
hue-cli skill update     # upgrade existing installs; never creates new ones
hue-cli skill remove
hue-cli skill install --skills-dir /path/to/skills
```

`install` is repeatable and upgrades an unmodified earlier version. `update`
only touches roots that already have the skill and fails if none do. `remove`
deletes only an unmodified skill file, and its directory only when empty.
Modified or foreign `SKILL.md` files and symlinks anywhere in the path are
refused: move them aside manually. A conflict in one root is reported without
blocking the others; the command then exits nonzero. `--skills-dir` disables
detection and uses only that root; `-v` reports each path and its outcome.

## Shell completion

Cobra provides Bash, Zsh, Fish and PowerShell scripts:

```sh
source <(hue-cli completion bash)
# Zsh (after compinit):
source <(hue-cli completion zsh)
# Fish:
hue-cli completion fish | source
# PowerShell:
hue-cli completion powershell | Out-String | Invoke-Expression
```

Resource completion performs a read-only bridge lookup with a two-second
timeout. Root commands complete names by case-insensitive prefix, with IDs as
descriptions where the shell supports them; Bash escapes spaces in the inserted
name. Duplicate names complete as IDs (scenes as `ROOM/SCENE` when that is
unique). `hue-cli agent` commands complete IDs, with names as descriptions.
`--bridge` completion uses saved IDs. No completion operation changes bridge state.

## Development

The module follows the usual Cobra layout: `cmd/hue-cli` holds `main`, `hue`
holds the bridge client, discovery, pairing, settings and name resolution, and
`cli` holds the Cobra commands, including `agent` and `skill`.

```sh
make lint   # gofmt check and go vet
make build
make test   # offline fake HTTPS bridge tests, including the race detector
```

Tests use temporary home directories and fake bridges. They never use saved
user credentials or change live lights, scenes, zones, or bridge configuration.
