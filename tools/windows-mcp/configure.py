"""Register this installation in ARTEX without exposing its DB credentials."""
import json
import os
import sys
from datetime import datetime, timezone
from pathlib import Path

import psycopg
from psycopg.types.json import Jsonb

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
NAME = "windows-computer-use"
AGENTS = ("mainagent", "worker", "auto", "pentest")


def connect():
    config_path = Path(os.environ.get("ARTEX_CONFIG", ROOT / "config.json"))
    config = json.loads(config_path.read_text(encoding="utf-8-sig"))["database"]
    dsn = os.environ.get("ARTEX_PG_DSN") or config.get("dsn")
    if dsn:
        return psycopg.connect(dsn, connect_timeout=10)
    options = {key: config[key] for key in
               ("host", "port", "user", "password", "dbname", "sslmode") if config.get(key)}
    return psycopg.connect(connect_timeout=10, **options)


def main():
    command = str(HERE / ".venv" / "Scripts" / "python.exe")
    args = ["-u", str(HERE / "launch.py")]
    env = {"PYTHONUTF8": "1", "ANONYMIZED_TELEMETRY": "false", "NO_COLOR": "1",
           "ARTEX_COMPUTER_USE_MANAGED": "1"}
    if not Path(command).is_file():
        raise RuntimeError("Local Python environment is missing")
    if not (ROOT / "skills" / "windows-computer-use" / "SKILL.md").is_file():
        raise RuntimeError("The ARTEX computer-use skill is missing")
    with connect() as conn:
        existing = conn.execute("SELECT id,command,args,env FROM mcp_servers WHERE name=%s", (NAME,)).fetchone()
        if existing and (existing[1] != command or existing[2] != args) and existing[3].get("ARTEX_COMPUTER_USE_MANAGED") != "1":
            raise RuntimeError("A different MCP already uses windows-computer-use; left it unchanged")
        agent_rows = conn.execute("SELECT id,key FROM agents WHERE key=ANY(%s)", (list(AGENTS),)).fetchall()
        if not agent_rows:
            raise RuntimeError("ARTEX has no runtime agents; initialize ARTEX first")
        snapshot = {
            "created_utc": datetime.now(timezone.utc).isoformat(),
            "previous_mcp_exists": bool(existing),
            "skill_visibility": conn.execute(
                "SELECT agent_id,skill_name,enabled FROM agent_skill_visibility WHERE skill_name=%s",
                (NAME,)).fetchall(),
        }
        backup = HERE / "backup" / "registration-before.json"
        backup.parent.mkdir(exist_ok=True)
        if not backup.exists():
            backup.write_text(json.dumps(snapshot, indent=2), encoding="utf-8")
        server_id = conn.execute("""
            INSERT INTO mcp_servers(name,transport,command,args,env,enabled,insecure)
            VALUES (%s,'stdio',%s,%s,%s,true,false)
            ON CONFLICT(name) DO UPDATE SET command=EXCLUDED.command,args=EXCLUDED.args,
                env=EXCLUDED.env,transport='stdio',enabled=true,insecure=false
            RETURNING id
            """, (NAME, command, Jsonb(args), Jsonb(env))).fetchone()[0]
        for agent_id, _ in agent_rows:
            # The skill's mcps field gates tools until the agent loads its guidance.
            conn.execute("""
                INSERT INTO agent_skill_visibility(agent_id,skill_name,enabled) VALUES (%s,%s,true)
                ON CONFLICT(agent_id,skill_name) DO UPDATE SET enabled=true
                """, (agent_id, NAME))
        print(json.dumps({"mcp_id": server_id, "name": NAME, "transport": "stdio",
                          "enabled": True, "agents": [key for _, key in agent_rows]}))


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        # Never print database DSNs, passwords, or a driver exception containing them.
        message = str(exc) if isinstance(exc, RuntimeError) else "Check ARTEX config and PostgreSQL."
        print(f"Registration failed ({type(exc).__name__}): {message}", file=sys.stderr)
        raise SystemExit(1)
