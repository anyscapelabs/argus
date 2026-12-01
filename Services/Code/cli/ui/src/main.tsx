import React from "react";
import { render } from "ink";
import path from "node:path";
import process from "node:process";
import { App } from "./app.js";
import { BridgeClient } from "./bridge.js";

function arg(flag: string, fallback?: string) {
  const i = process.argv.indexOf(flag);
  if (i >= 0 && i + 1 < process.argv.length) return process.argv[i + 1];
  return fallback;
}

const cwd = path.resolve(arg("--cwd", process.cwd())!);
const bridgeCmd = arg("--bridge-cmd", path.resolve(cwd, "argus"))!;
const bridgeArgsRaw = arg("--bridge-args", "ui-bridge")!;
const bridgeArgs = bridgeArgsRaw.split(" ").filter(Boolean);

const bridge = new BridgeClient(bridgeCmd, bridgeArgs, cwd);

function enterAltScreen() {
  if (process.stdout.isTTY) {
    process.stdout.write("\x1b[?1049h\x1b[H");
  }
}
function leaveAltScreen() {
  if (process.stdout.isTTY) {
    process.stdout.write("\x1b[?1049l");
  }
}

enterAltScreen();
const app = render(<App bridge={bridge} />, {
  exitOnCtrlC: false,
  patchConsole: false,
});
app.waitUntilExit().finally(() => {
  leaveAltScreen();
});
process.on("exit", leaveAltScreen);
process.on("SIGINT", () => { bridge.close(); leaveAltScreen(); process.exit(0); });
process.on("SIGTERM", () => { bridge.close(); leaveAltScreen(); process.exit(0); });
