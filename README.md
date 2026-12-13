# go-hue-cli

A small Philips Hue CLI in Go using Hue API v2. Root commands are for people:
they accept resource names or IDs and complete names in the shell. The
`hue-cli agent` commands are for agents and scripts: exact resource IDs only and
always JSON.

## Install and pair

Requires a Hue bridge supporting API v2. Release binaries do not require Go.
After the first release is published, install through Homebrew on macOS or
Scoop on Windows:

```sh
brew install --cask hilli/tap/hue-cli
```

```powershell
scoop bucket add hilli https://github.com/hilli/scoop-bucket
scoop install hilli/hue-cli
```

[GitHub Releases](https://github.com/hilli/go-hue-cli/releases) will also provide:

| Platform | Architectures | Downloads |
| --- | --- | --- |
| macOS | Intel, Apple Silicon | `.tar.gz` |
| Windows | x86-64, ARM64 | `.zip` |
| Linux | x86-64, ARM64 | `.tar.gz`, `.deb`, `.rpm`, `.apk`, Arch Linux packages |

Archives include the binary, license, README and Bash/Zsh/Fish/PowerShell
completion scripts. Linux packages install Bash, Zsh and Fish completions;
Homebrew registers them for supported shells. Scoop includes the scripts but
does not edit your PowerShell profile; see [Shell completion](#shell-completion).
Release downloads include `checksums.txt`. The macOS binaries are not signed or
notarized; the Homebrew cask removes quarantine from its installed `hue-cli`
binary, matching the reference package setup.

To install from source, use Go 1.27 or newer:

```sh
go install github.com/hilli/go-hue-cli/cmd/hue-cli@latest
# Or build this checkout:
make build

hue-cli --version
```

Then discover and pair:

```sh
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
hue-cli lights set "Entre skohylde" --on --brightness 45
hue-cli lights set "Bad dør" --off
hue-cli lights set "Bad dør" "Entre skohylde" --off
hue-cli lights get "Bad dør" "Entre skohylde"
hue-cli lights set LIGHT_UUID --off

hue-cli rooms list
hue-cli rooms get Stue
hue-cli rooms set Stue --on --brightness 30
hue-cli zones list
hue-cli zones set Upstairs Køkken --off
hue-cli groups list
hue-cli groups get Stue
hue-cli groups set zone/Upstairs --on
hue-cli groups set Home --off

hue-cli scenes list
hue-cli scenes get Stue/Relax
hue-cli scenes activate Stue/Relax

hue-cli motion-zones list
hue-cli motion-zones get Hallway
hue-cli motion-zones disable Hallway
hue-cli motion-zones enable Hallway

hue-cli entertainment-areas list
hue-cli entertainment-areas get "TV area"
hue-cli entertainment-areas stop "TV area"
```

Names match exactly first, then case-insensitively. Ambiguous names fail without
changing anything and suggest qualified names when available. Scenes accept
`ROOM/SCENE` or `ZONE/SCENE`, even when the bare name is unique; lights also accept
`ROOM/LIGHT`. For example, use `lights get "Office/Desk"` when several rooms have
a Desk light. If names and location still cannot distinguish resources, the CLI
shows their IDs instead of guessing. Hue `grouped_light` services have no names
of their own, so `groups` uses its owner's name: a room or zone name,
`room/NAME` or `zone/NAME` when a room and zone share a name, or `Home` for the
bridge-wide group. A group whose owner cannot be found is shown as, for example,
`(unknown room)` and can only be addressed by ID.

Default output is for people: lists are sorted by name, lights and containers
show on/off and brightness, scenes show their room/zone and status, and
motion-aware zones show enabled/disabled and health, and entertainment areas
show their type and whether they are streaming. Details summarize the
resource rather than dumping JSON. UUIDs are omitted unless needed to distinguish
otherwise identical names or address an unnamed resource. For example:

```text
$ hue-cli scenes list
SCENE   ROOM / ZONE     STATUS
Dimmed  Kontoret (room) inactive
Relax   Stue (room)     active
Relax   Upstairs (zone) inactive

$ hue-cli scenes activate Stue/Relax
Accepted: Relax in Stue - activate scene.
```

`Accepted` confirms the bridge accepted the request, not that lights have
finished changing. Add `--json` for the unchanged raw, ID-sorted resource format.
Human context requires extra read-only room/zone or group-state lookups; failures
are reported rather than silently presenting guessed names or states.

`groups` exposes Hue `grouped_light` services. `rooms` and `zones` expose their
named containers; `get` includes their `grouped_light` state, and `set` resolves
the container's service ID before sending a single grouped-light update.
Containers without a light service remain readable (shown as `no light service`)
but cannot be switched. Invalid or ambiguous services are errors, never guessed. Scene activation uses
`recall.action=active`. Creating/deleting resources is intentionally out of scope.

`--on` and `--off` are switches that take no value, and combining them is
rejected. The older `--on true` and `--on false` forms are rejected with a hint
before anything is sent. Brightness is a finite
percentage from 0 through 100. Setting brightness alone does not implicitly turn
a light on; add `--on` when needed. The bridge
enforces device capabilities and may clamp supported brightness levels.
With multiple paired bridges, add `--bridge BRIDGE_ID`; selection is otherwise
automatic only when exactly one bridge is paired. IDs are scoped to that bridge.

`get` and `set` for lights, rooms, zones and groups take several names or IDs;
completion keeps offering the targets not yet given. Every target is resolved
first, including each room's or zone's light service, so an unknown, ambiguous or
unswitchable target fails the command before anything changes. Names that refer
to the same resource are handled once. Writes are then sent one target at a
time, and the bridge has no multi-resource transaction: if one is rejected, the
command prints the targets already accepted, names the failed target and those
not attempted, and exits 1. Read their state before retrying. Hue recommends
about one group command per second, so large batches of rooms or groups may
reach the bridge's rate limit, which is reported as an error.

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

### Entertainment areas

Entertainment areas use the bridge's **`entertainment_configuration`** resource.
Listing and reading return its `metadata.name`, `configuration_type`, `status`
(`active` while an application streams to it), `active_streamer`,
`light_services` and `channels` as the bridge reports them. `stop` sends only
`{"action":"stop"}` to `/clip/v2/resource/entertainment_configuration/ID`, which
ends the active stream, such as a TV sync box or PC app, regardless of which
application started it. The streaming application may start it again.

This CLI does not create, edit or start entertainment areas or stream to them.
See the [entertainment configuration API](https://developers.meethue.com/develop/hue-api-v2/api-reference/#resource_entertainment_configuration).

## Listen for events

```sh
hue-cli events
hue-cli events --bridge BRIDGE_ID
hue-cli agent events
hue-cli events --json
```

These commands listen to the bridge's `/eventstream/clip/v2` SSE endpoint;
they never poll for changes or write to the bridge. Stop with Ctrl-C (a clean,
successful exit). Human output shows only the reported changes, with cached
names and room/zone context, for example:

```text
2026-12-09T15:00:00Z  Light Desk in Office: off
2026-12-09T15:00:01Z  Scene Relax in Upstairs: scene active
2026-12-09T15:00:02Z  Motion sensor Hallway in Office: motion detected
```

Human mode reads one bounded resource snapshot after each connection, then
updates its name/owner cache from add/update/delete events. Partial updates do
not invent omitted on/off, brightness or sensor readings. Unknown resources
use a readable type and `(unnamed)`, not a UUID; unfamiliar fields are summarized
as changed. Use JSON for the complete details.

`agent events` and `events --json` emit **JSON Lines**, one complete record per
SSE frame, without name lookups or enrichment:

```json
{"sse_id":"1733756400:0","sse_event":"message","data":[{"creationtime":"2026-12-09T15:00:00Z","id":"22222222-2222-4222-8222-222222222222","type":"update","data":[{"id":"11111111-1111-4111-8111-111111111111","type":"light","on":{"on":false}}]}]}
```

Every record has exactly these wrapper fields:

| Field | Meaning |
| --- | --- |
| `sse_id` | SSE resume cursor, retained across frames until changed; `""` when absent or reset. This is not a resource ID. |
| `sse_event` | SSE event type, defaulting to `"message"` when not specified. |
| `data` | Complete Hue event array from the frame. Each envelope can contain several partial resource changes in its own `data` array. Unknown event types, fields and numeric precision are preserved. |

Comments/keepalives do not produce records. Startup and reconnect diagnostics
go only to stderr, including in human mode. Network interruptions, HTTP 429 and
server errors reconnect with exponential backoff from 1 to 30 seconds, using
`Last-Event-ID` from the last fully processed frame. This is not a durable or
exactly-once event log: a bridge may miss or replay events across disconnections.
Read current state separately when reconciliation is needed.

Streams use the selected bridge's saved key and certificate pin and refuse
redirects. Connection, TLS-handshake and response-header waits are bounded,
but the stream body has no lifetime timeout. Authorization, certificate,
malformed JSON/IDs, oversized frames (over 1 MiB) and output failures stop
with a visible error; already emitted complete records remain valid.
Truncated frames are discarded without advancing the resume cursor.

## Agents and scripts

`hue-cli agent` mirrors the resource commands but accepts only exact resource
IDs and always prints JSON, so results never depend on name matching:

```sh
hue-cli agent bridges
hue-cli agent lights list
hue-cli agent lights get LIGHT_UUID
hue-cli agent lights get LIGHT_UUID OTHER_LIGHT_UUID
hue-cli agent --bridge BRIDGE_ID lights set LIGHT_UUID --on
hue-cli agent lights set LIGHT_UUID OTHER_LIGHT_UUID --off
hue-cli agent rooms set ROOM_UUID --brightness 30
hue-cli agent scenes activate SCENE_UUID
hue-cli agent motion-zones disable MOTION_AREA_CONFIGURATION_UUID
hue-cli agent entertainment-areas stop ENTERTAINMENT_CONFIGURATION_UUID
hue-cli agent events
```

Discovery and pairing stay root commands, because pairing needs a person to
press the bridge link button. Resource lists are arrays sorted by resource ID
(`[]` when empty); `get` returns one resource object with Hue field names and
state. Room/zone `get` adds a `grouped_light` object when that service exists;
containers without one are returned without fabricated state. Writes return
`{"accepted":true,"id":"...","type":"light"}` with the relevant resource type.
With two or more ID arguments, `get` returns an array of resource objects and
`set` an array of write results, both in argument order with repeated IDs
included once. Every ID must exist before anything is read in detail or written.
A write result that was not accepted has `"accepted":false` and an `error`
string; targets after a failed write are reported with
`"error":"not attempted after an earlier failure"`, and the command exits 1.
A single ID keeps the single-object shapes.
This acknowledges bridge acceptance, **not** physical state convergence; read
state afterward when necessary. Bridge listing and pairing output omit
credentials and pins. Root commands with `--json` produce the same shapes.

Successful data goes only to stdout. Pairing guidance, event connection status
and actionable errors go to stderr. Failures exit 1, including Hue errors inside
HTTP 200 responses. Finite commands do not print success output on failure, except that a
multi-target `set` reports the targets accepted before a failed write;
an event stream may have emitted complete records before a later failure.
Help, shell scripts and `skill` output remain text.
Ordinary requests have a 10-second timeout and are not automatically retried;
event streams use the reconnect behavior described above. No requests follow
redirects. After an interrupted/failed write, read state before retrying:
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
The selected skills base can be symlinked or have symlinked ancestors, including
macOS `/var` and `/tmp`. Symlinks in the managed `hue-cli/SKILL.md` tail and
modified or foreign files are refused: move them aside manually.
A conflict in one root is reported without
blocking the others; the command then exits nonzero. `--skills-dir` disables
detection and uses only that root; `-v` reports each path and its outcome.
`--bridge` is rejected for all skill commands: skills are local and bridge-independent.

Do not edit or replace managed skill files concurrently with these commands.
Ownership is checked by exact content and file identity, including a recheck
before an upgrade. Portable rename/unlink is not a conditional filesystem
transaction: a concurrent replacement after the final check can still be
overwritten or removed. The installer does not claim protection against another
process modifying the same directory at that instant.

## Shell completion

Cobra provides Bash, Zsh, Fish and PowerShell scripts. Bash also requires the
`bash-completion` package to be installed and loaded in the shell:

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
timeout. Root commands complete names with room/zone context where available;
both unique bare names and qualified names are offered. Typed prefix casing is
preserved so case-sensitive shell filtering cannot discard a case-insensitive
name match (`stue/rea<Tab>` completes to `stue/read`). Bash escapes spaces in the
inserted name. Duplicate names use `ROOM/NAME` when possible, and fall back to
IDs only when human context cannot distinguish them. `hue-cli agent` commands
complete IDs, with names as descriptions.
`--bridge` completion uses saved IDs. No completion operation changes bridge state.
For Bash and Zsh, start with an unquoted prefix (`bad<Tab>`); the shell inserts
the necessary escaping for spaces. The generated Cobra scripts do not complete
inside an unfinished single or double quote. Complete first, or escape an
already-typed space as `bad\ d<Tab>`.

## Development

The module follows the usual Cobra layout: `cmd/hue-cli` holds `main`, `hue`
holds the bridge client, discovery, pairing, settings and name resolution, and
`cli` holds the Cobra commands, including `agent` and `skill`.

`.mise.toml` pins Go and golangci-lint; run `mise install` to get them. Keep its
golangci-lint version in step with `.github/workflows/lint.yaml`.

```sh
make lint   # gofmt check and go vet
golangci-lint run ./...
make build
make test   # offline fake HTTPS bridge tests, including the race detector
```

Tests use temporary home directories and fake bridges. They never use saved
user credentials or change live lights, scenes, zones, or bridge configuration.
The interactive completion tests press Tab through real Bash Readline and Zsh
ZLE in pseudo-terminals, without executing the completed commands. They need
Python 3 (standard library only) and the corresponding shell; Bash additionally
needs `bash-completion`. Set `HUE_BASH_COMPLETION=/path/to/bash_completion` for a
nonstandard installation. Missing optional shell dependencies are reported as
skipped tests.

## Releases

The tag workflow uses GoReleaser v2 to build six `CGO_ENABLED=0` targets and
publish archives, checksums and Linux packages. It opens update PRs in
`hilli/homebrew-tap` and `hilli/scoop-bucket`, so Homebrew and Scoop
availability waits for those PRs to be merged. Release binaries embed the version,
commit and build date shown by `hue-cli --version`; development builds report
`dev` and `unknown` metadata.

Before creating a `vX.Y.Z` tag, move the appropriate entries from
`CHANGELOG.md`'s `[Unreleased]` section into `## [X.Y.Z] - YYYY-MM-DD`.
The workflow rejects missing or empty version sections, uses that section as
the release notes and verifies it in the published release. Manual workflow
runs must also target a version tag, not a branch.

Configure these repository secrets:

| Secret | Purpose |
| --- | --- |
| `PACKAGES_TOKEN` | Token with Contents and Pull requests read/write access to `hilli/homebrew-tap` and `hilli/scoop-bucket`. |
| `MASTODON_CLIENT_ID` | Optional Mastodon app client key. |
| `MASTODON_CLIENT_SECRET` | Optional Mastodon app client secret. |
| `MASTODON_ACCESS_TOKEN` | Optional Mastodon app token with `write:statuses` permission on `mastodon.social`. |

Configure all three Mastodon secrets or none; announcements are disabled when
they are absent. The workflow's automatic `GITHUB_TOKEN` publishes this
repository's release, so it needs no separately configured release token.

Validate packaging locally without publishing or modifying package-manager
repositories:

```sh
goreleaser check
goreleaser release --snapshot --clean
```

Generated artifacts go into ignored `dist/`; the `make completions` pre-hook
writes ignored `completions/`. Snapshot mode skips publishing and announcements
and requires no release credentials.
