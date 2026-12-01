# Argus Code delegation

Argus Agent includes Argus Code as a local sidecar. When the main agent has a
focused software task, it can call `delegate_code` and receive the specialist's
report in the same conversation.

The sidecar uses the desktop app's existing Argus service key and the router's
automatic model selection. The key is passed in a private, in-memory stdin
payload; the sidecar starts with an empty environment and the key is not written
into the project or an Argus Code configuration file.

`plan` delegation is read-only. `build` delegation asks for a separate approval
before it may edit files or run development commands, and its access is limited
to the selected workspace.

## Building a desktop package

The desktop build expects an Argus Code checkout inside this repository at
`Services/Code/cli`. Set `ARGUS_CODE_SOURCE` when it lives elsewhere:

```sh
ARGUS_CODE_SOURCE=/path/to/argus-code task package
```

The build creates `bin/argus-code` (or `argus-code.exe`) for the target
platform. Linux packages install it beside `argus-agent`, macOS packages place
it in the app's `Resources` directory, and Windows installers copy it beside
the desktop executable.
