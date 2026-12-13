---
name: hue-cli
description: Use when asked to inspect or control Philips Hue lights, rooms, zones, grouped lights, scenes, motion-aware zones or entertainment areas with the hue-cli CLI, or listen for Hue events. Supports reading state, switching on or off, setting brightness, activating scenes, enabling/disabling motion-aware zones, stopping active entertainment areas, and passive event streaming.
---

# Philips Hue control and events

Run `hue-cli skill show` to read the complete guide bundled with the installed
binary before controlling lights. If that command is unavailable, use
`hue-cli agent --help` and the relevant subcommand's `--help`; do not guess flags.

Use the `hue-cli agent` commands: they take exact resource IDs and always print
JSON. List resources to map the user's names to IDs, ask when a name matches
more than one resource, read state before changing it, and treat
`"accepted":true` as the bridge accepting a request, not as observed state.
Pairing is a human setup step; never read hue-cli's configuration or keys.

Use `hue-cli agent events` for passive JSONL event listening, not state polling.
Read the bundled guide for the record shape and reconnect behavior. Bound the
listening task and stop it afterwards; never change devices to generate events
without the user's explicit request.
