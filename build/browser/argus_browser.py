#!/usr/bin/env python3
"""Argus autonomous browser sidecar.

Reads one JSON request from stdin, runs a browser-use agent against the same
Chrome the desktop app is driving (or its own headless Chromium when no CDP
endpoint is supplied), and writes one JSON report to stdout:

    {"result": "...", "steps": 0, "error": ""}

The desktop launches this binary with an empty environment and hands the router
credential over stdin only, so nothing secret is persisted or visible in `ps`.
It is intentionally a separate process: the deterministic Go browser owns the
accessibility-tree verbs and their per-action approval gate, while an
autonomous run needs one approval up front.
"""

from __future__ import annotations

import asyncio
import json
import sys
from typing import Any


def fail(message: str) -> None:
    print(json.dumps({"result": "", "steps": 0, "error": message}), flush=True)
    raise SystemExit(0)


def read_request() -> dict[str, Any]:
    raw = sys.stdin.read()
    if not raw.strip():
        fail("no request was provided on stdin")
    try:
        req = json.loads(raw)
    except json.JSONDecodeError as error:
        fail(f"invalid request JSON: {error}")
    if not isinstance(req, dict):
        fail("the request must be a JSON object")
    return req


def final_text(result: Any) -> str:
    for name in ("final_result", "extracted_content", "result"):
        value = getattr(result, name, None)
        if callable(value):
            try:
                value = value()
            except TypeError:
                continue
        if isinstance(value, str) and value.strip():
            return value.strip()
    if isinstance(result, str):
        return result.strip()
    return "" if result is None else str(result).strip()


def step_count(result: Any) -> int:
    for name in ("history", "steps", "all_results"):
        value = getattr(result, name, None)
        if value is not None:
            try:
                return len(value)
            except TypeError:
                continue
    return 0


async def run(req: dict[str, Any]) -> Any:
    try:
        from browser_use import Agent, Browser, BrowserConfig
        from browser_use.llm import ChatOpenAI
    except Exception as error:  # pragma: no cover - packaging guard
        fail(f"browser-use is not available in this build: {error}")

    router = (req.get("router_url") or "").strip()
    api_key = (req.get("api_key") or "").strip()
    model = (req.get("model") or "auto").strip()
    if not router or not api_key:
        fail("the router credential is missing")

    llm = ChatOpenAI(model=model, api_key=api_key, base_url=router.rstrip("/"))

    cdp = (req.get("cdp_url") or "").strip()
    config = BrowserConfig(cdp_url=cdp) if cdp else BrowserConfig(headless=True)
    browser = Browser(config=config)
    agent = Agent(task=req["task"], llm=llm, browser=browser)
    try:
        return await agent.run()
    finally:
        try:
            await browser.kill()
        except Exception:
            pass


def main() -> None:
    req = read_request()
    task = (req.get("task") or "").strip()
    if not task:
        fail("the task is empty")
    try:
        result = asyncio.run(run(req))
    except SystemExit:
        raise
    except Exception as error:  # pragma: no cover - the model/browser failed
        fail(f"{type(error).__name__}: {error}")
    print(
        json.dumps(
            {"result": final_text(result), "steps": step_count(result), "error": ""}
        ),
        flush=True,
    )


if __name__ == "__main__":
    main()
