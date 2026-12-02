"""Export tool schemas from the pinned local MCP without desktop input actions."""
import json
import os
from pathlib import Path
import queue
import subprocess
import sys
import threading

root = Path(sys.argv[1])
output = Path(sys.argv[2])
env = dict(os.environ, ANONYMIZED_TELEMETRY="false", PYTHONUTF8="1")
proc = subprocess.Popen(
    [str(root / "tools/windows-mcp/.venv/Scripts/python.exe"), "-u",
     str(root / "tools/windows-mcp/launch.py")],
    stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
    text=True, encoding="utf-8", env=env,
)
replies = queue.Queue()

def read():
    for line in proc.stdout:
        try:
            replies.put(json.loads(line))
        except ValueError:
            pass
    replies.put(None)

threading.Thread(target=read, daemon=True).start()

def send(message):
    proc.stdin.write(json.dumps(dict(jsonrpc="2.0", **message)) + "\n")
    proc.stdin.flush()

def call(number, method, params):
    send(dict(id=number, method=method, params=params))
    while True:
        reply = replies.get(timeout=60)
        if reply is None:
            raise RuntimeError("MCP exited before replying")
        if reply.get("id") == number:
            if "error" in reply:
                raise RuntimeError(reply["error"])
            return reply["result"]

try:
    call(1, "initialize", dict(protocolVersion="2024-11-05", capabilities={},
                             clientInfo=dict(name="artex-catalog-export", version="1")))
    send(dict(method="notifications/initialized", params={}))
    tools = call(2, "tools/list", {})["tools"]
    expected = set("ControlStatus Snapshot Screenshot Click Type Scroll Move Shortcut App Wait WaitFor".split())
    assert {tool["name"] for tool in tools} == expected
    output.write_text(json.dumps(dict(package="windows-mcp==0.8.8", tools=tools),
                                 ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(dict(tools=len(tools), bytes=output.stat().st_size)))
finally:
    subprocess.run(["taskkill", "/T", "/F", "/PID", str(proc.pid)],
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    proc.wait(timeout=15)
