import { spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import readline from "node:readline";
import { PROTOCOL_VERSION, type Envelope, type ServerEvent } from "./protocol.js";

export class BridgeClient {
  private child: ChildProcessWithoutNullStreams;
  private nextID = 1;
  private handlers = new Set<(ev: ServerEvent) => void>();

  constructor(cmd: string, args: string[], cwd: string) {
    this.child = spawn(cmd, args, { cwd, stdio: ["pipe", "pipe", "pipe"], env: process.env });
    this.child.stderr.on("data", () => {});
    const rl = readline.createInterface({ input: this.child.stdout });
    rl.on("line", (line) => {
      if (!line.trim()) return;
      try {
        const ev = JSON.parse(line) as ServerEvent;
        for (const h of this.handlers) h(ev);
      } catch {
        for (const h of this.handlers) h({ v: PROTOCOL_VERSION, type: "error", error: `bad json from bridge: ${line}` } as ServerEvent);
      }
    });
  }

  on(handler: (ev: ServerEvent) => void) {
    this.handlers.add(handler);
    return () => this.handlers.delete(handler);
  }

  send<T>(type: string, data?: T) {
    const id = `req-${this.nextID++}`;
    const env: Envelope<T> = { v: PROTOCOL_VERSION, type, id, data };
    this.child.stdin.write(JSON.stringify(env) + "\n");
    return id;
  }

  close() {
    try { this.send("quit"); } catch {}
    setTimeout(() => this.child.kill(), 200);
  }
}
