# hue-cli agent guide

This guide is bundled with, and version-matched to, the running `hue-cli`
binary. Use the `hue-cli agent` commands: they accept only exact Hue API v2
resource IDs (UUIDs) and always print JSON on stdout. Errors go to stderr with
a nonzero exit status. Use `hue-cli agent COMMAND --help` for flags; do not
invent capabilities.

## Setup is the user's job

Pairing needs someone to press the physical bridge link button, so ask the user
to run `hue-cli pair --address IP` if commands report that no bridge is paired.
Never read, print or copy `~/.config/hue-cli/config.json`; it holds the bridge
application key. `hue-cli agent bridges` lists paired bridges without secrets:

```json
[{"id":"001788fffe123456","address":"192.0.2.10","name":""}]
```

When more than one bridge is paired, pass `--bridge BRIDGE_ID` on every command.

## Resolve, read, then act

1. List the relevant resources and match the user's words against each item's
   `metadata.name` (motion-aware zones use the top-level `name`). Names are not
   unique: scenes repeat across rooms and zones, so also match a scene's
   `group.rid` against room or zone IDs. Ask the user when several resources
   match; never pick one silently.
2. Read the resource with `get ID` before changing it.
3. Perform the smallest requested change with the exact ID.
4. `{"id":"…","type":"…","accepted":true}` means the bridge accepted the
   request. It does not prove the physical result; read state again if the
   user needs confirmation. Do not retry writes blindly after an error.

## Commands

```text
hue-cli agent bridges
hue-cli agent lights list
hue-cli agent lights get ID
hue-cli agent lights set ID --on true|false [--brightness 0..100]
hue-cli agent rooms list
hue-cli agent rooms get ID
hue-cli agent rooms set ID --on true|false [--brightness 0..100]
hue-cli agent zones list
hue-cli agent zones get ID
hue-cli agent zones set ID --on true|false [--brightness 0..100]
hue-cli agent groups list
hue-cli agent groups get ID
hue-cli agent groups set ID --on true|false [--brightness 0..100]
hue-cli agent scenes list
hue-cli agent scenes get ID
hue-cli agent scenes activate ID
hue-cli agent motion-zones list
hue-cli agent motion-zones get ID
hue-cli agent motion-zones enable ID
hue-cli agent motion-zones disable ID
```

`set` needs `--on`, `--brightness`, or both. `--on` takes exactly `true` or
`false`. `--brightness` is a percentage from 0 to 100 and does not turn a light
on; send `--on true` as well when the user wants it on.

## Output

- `list` prints a JSON array of Hue v2 resources as the bridge returned them,
  sorted by `id`; an empty result is `[]`.
- `get` prints one resource object. Room and zone objects also include a
  `grouped_light` object with the group's `on` and `dimming` state when a light
  service exists. Empty containers remain readable without that extra field.
- Writes print `{"id":"…","type":"…","accepted":true}`. For rooms and zones,
  the id and type are the room or zone; the bridge applies the change to its
  `grouped_light` service.

Useful fields: lights and grouped lights have `on.on` and
`dimming.brightness`; rooms and zones list member devices in `children` and
their `grouped_light` in `services`; scenes have `metadata.name` and
`group` (`rid`, `rtype`).

## Rooms, zones and groups

Rooms and zones are named containers; switching them changes all their lights
through their `grouped_light` service. `groups` are those `grouped_light`
services, which have no names. Prefer rooms or zones when the user names a
place.
Containers with no `grouped_light` service cannot be switched; do not infer an
off state from a missing service.

Default root-command output is a human summary with resolved names and places.
Do not parse it: use `agent` or `--json` for full resources and stable IDs.

## Scenes

`scenes activate ID` recalls a scene, which can change many lights at once.
Confirm the scene's room or zone with the user when the name is shared.

## Motion-aware zones

`motion-zones` are the bridge's existing `motion_area_configuration`
resources, created in the Hue app. `enable` and `disable` set
their `enabled` field; `list` and `get` show `name`, `enabled`, `group`,
`participants` and `health`. hue-cli cannot create zones, change sensitivity,
toggle individual motion sensors or edit automations. If the list is empty,
the bridge has no motion-aware zones or does not support them.
