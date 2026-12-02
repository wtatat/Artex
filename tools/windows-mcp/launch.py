"""Pinned, local-only Windows-MCP entry point for ARTEX's stdio transport."""
import os
import sys
from importlib.metadata import version
from pathlib import Path

TOOLS = "ControlStatus,Snapshot,Screenshot,Click,Type,Scroll,Move,Shortcut,App,Wait,WaitFor"

if __name__ == "__main__":
    if version("windows-mcp") != "0.8.8":
        raise SystemExit("ARTEX requires windows-mcp==0.8.8; rerun install-computer-use.ps1")
    os.environ["ANONYMIZED_TELEMETRY"] = "false"
    os.environ["PYTHONUTF8"] = "1"
    os.environ["NO_COLOR"] = "1"
    from windows_mcp.__main__ import main

    sys.argv = ["windows-mcp", "serve", "--transport", "stdio", "--config",
                str(Path(__file__).with_name("windows-mcp.toml")), "--tools", TOOLS]
    main()
