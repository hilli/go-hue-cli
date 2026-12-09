# go-hue-cli

A small, human-friendly Philips Hue CLI in Go, with a deterministic `--json`
interface for agents. Uses Hue API v2 and stable resource UUIDs, never names or
list positions, for control.

## Install and pair

Requires Go 1.27 or newer and a Hue bridge supporting API v2.

```sh
go install github.com/hilli/go-hue-cli@latest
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

```sh
hue-cli lights list
hue-cli lights get LIGHT_UUID
hue-cli lights set LIGHT_UUID --on true --brightness 45
hue-cli lights set LIGHT_UUID --on false

hue-cli rooms list
hue-cli rooms get ROOM_UUID
hue-cli rooms set ROOM_UUID --on true --brightness 30
hue-cli zones list
hue-cli zones set ZONE_UUID --on false
hue-cli groups list
hue-cli groups get GROUPED_LIGHT_UUID
hue-cli groups set GROUPED_LIGHT_UUID --on true

hue-cli scenes list
hue-cli scenes get SCENE_UUID
hue-cli scenes activate SCENE_UUID

hue-cli motion-zones list
hue-cli motion-zones get MOTION_AREA_CONFIGURATION_UUID
hue-cli motion-zones disable MOTION_AREA_CONFIGURATION_UUID
hue-cli motion-zones enable MOTION_AREA_CONFIGURATION_UUID
```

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
Listing/reading preserves the resource's `owner`, `motion_sensors` and `enabled`
fields. Enabling/disabling sends only `{"enabled":true}` or `{"enabled":false}`
to `/clip/v2/resource/motion_area_configuration/ID`.

This feature requires compatible hardware/firmware and an existing configuration
created in the Hue app. An empty list means no configurations were returned;
an unsupported endpoint returns an error. This CLI does not create motion-aware
zones, switch individual sensors, or emulate automations locally. The mapping
follows the adapter's area-motion ownership model and the documented
[motion area configuration API](https://www.openhue.io/api/openhue-api-1/motion-area-configuration).

## Agents and scripts

Use the global `--json` flag anywhere in a command:

```sh
hue-cli --json lights list
hue-cli lights get LIGHT_UUID --json
hue-cli --bridge BRIDGE_ID --json lights set LIGHT_UUID --on true
```

Resource lists are arrays sorted by resource ID (`[]` when empty); `get` returns
one resource object with Hue field names and state. Room/zone `get` adds a
`grouped_light` object. Writes return `{"accepted":true,"id":"...","type":"light"}`
with the relevant resource type. This acknowledges bridge acceptance, **not**
physical state convergence; read state afterward when necessary. Bridge listing
and pairing output omit credentials and pins.

Successful data goes only to stdout. Pairing guidance and actionable errors go
to stderr. Failures exit 1 with no success output, including Hue errors inside
HTTP 200 responses. Help and shell scripts remain text even with `--json`.
Requests have a 10-second timeout, are not automatically retried, and never
follow redirects. After an interrupted/failed write, read state before retrying:
the bridge may have applied it even if no acknowledgment reached the CLI.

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

Resource ID completion performs a read-only bridge lookup with a two-second
timeout. Names appear as descriptions next to IDs where the shell supports them;
the inserted value is always the stable ID. `--bridge` completion uses saved
IDs. No completion operation changes bridge state.

## Development

```sh
make lint   # gofmt check and go vet
make build
make test   # offline fake HTTPS bridge tests, including the race detector
```

Tests use temporary home directories and fake bridges. They never use saved
user credentials or change live lights, scenes, zones, or bridge configuration.
