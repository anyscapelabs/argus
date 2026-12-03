# Argus browser sidecar

`browser_task` is opt-in. When `argus-browser` is next to the Argus binary (or in
`Argus.app/Contents/Resources`, or on `PATH`), the tool is offered to the model;
when it is absent the tool is hidden, so a build without the sidecar is still
correct.

## Build

```sh
cd build/browser
python3 -m venv .venv && . .venv/bin/activate
pip install -r requirements.txt pyinstaller
pyinstaller --clean --noconfirm argus-browser.spec
```

Copy `dist/argus-browser` to the same directory as the packaged app binary (the
release tasks do this for `argus-code`; the optional `browser-sidecar` workflow
uploads the per-OS artifact for that step).

The desktop passes the router credential over stdin and starts the process with
an empty environment, matching the `argus-code` sidecar.
