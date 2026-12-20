#!/usr/bin/env python3
"""Render a Mahoujin API-format workflow locally and run it against ComfyUI.

Used to validate an audio workflow before saving it into ComfyUI's
user/default/workflows directory. Standard library only.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
import time
import urllib.request

PLACEHOLDER = re.compile(r"\{\{\s*([A-Za-z0-9_.-]+)\s*\}\}")


def render(value, inputs: dict, used: set[str]):
    if isinstance(value, dict):
        return {key: render(item, inputs, used) for key, item in value.items()}
    if isinstance(value, list):
        return [render(item, inputs, used) for item in value]
    if isinstance(value, str):
        match = PLACEHOLDER.fullmatch(value.strip())
        if match:
            name = match.group(1)
            if name not in inputs:
                raise SystemExit(f"缺少输入字段: {name}")
            used.add(name)
            return inputs[name]

        def replace(token: re.Match) -> str:
            name = token.group(1)
            if name not in inputs:
                raise SystemExit(f"缺少输入字段: {name}")
            used.add(name)
            return str(inputs[name])

        return PLACEHOLDER.sub(replace, value)
    return value


def post(base: str, path: str, payload: dict) -> dict:
    data = json.dumps(payload).encode("utf-8")
    request = urllib.request.Request(base + path, data=data, headers={"Content-Type": "application/json"})
    with urllib.request.urlopen(request, timeout=60) as response:
        return json.loads(response.read().decode("utf-8"))


def get(base: str, path: str) -> dict:
    with urllib.request.urlopen(base + path, timeout=60) as response:
        return json.loads(response.read().decode("utf-8"))


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--workflow", required=True)
    parser.add_argument("--input", required=True)
    parser.add_argument("--base", default="http://127.0.0.1:8188")
    parser.add_argument("--timeout", type=float, default=900)
    args = parser.parse_args()

    for stream in (sys.stdout, sys.stderr):
        if hasattr(stream, "reconfigure"):
            stream.reconfigure(encoding="utf-8", errors="replace")

    workflow = json.load(open(args.workflow, "r", encoding="utf-8"))
    inputs = json.load(open(args.input, "r", encoding="utf-8"))
    used: set[str] = set()
    prompt = render(workflow, inputs, used)
    print("使用的输入字段:", ", ".join(sorted(used)))

    response = post(args.base, "/prompt", {"prompt": prompt, "client_id": "mahoujin-sfx-validate"})
    if response.get("node_errors"):
        print(json.dumps(response["node_errors"], ensure_ascii=False, indent=2))
        return 1
    prompt_id = response.get("prompt_id", "")
    if not prompt_id:
        print("提交失败:", response)
        return 1
    print("prompt_id:", prompt_id)

    started = time.monotonic()
    while time.monotonic() - started < args.timeout:
        history = get(args.base, "/history/" + prompt_id)
        entry = history.get(prompt_id)
        if entry:
            status = entry.get("status", {})
            if status.get("status_str") == "error":
                print(json.dumps(status, ensure_ascii=False, indent=2))
                return 1
            if status.get("completed"):
                print(json.dumps(entry.get("outputs", {}), ensure_ascii=False, indent=2))
                return 0
        time.sleep(3)
    print("等待超时；远端任务可能仍在执行", file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main())
