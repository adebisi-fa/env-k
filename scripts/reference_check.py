#!/usr/bin/env python3
"""Check the configuration reference against the real binaries.

Flags: every flag a component's help prints (except --help/-h) must appear on
its reference page. Environment names: every env-like token on a page must
appear in the source tree that owns that component.

Usage: reference_check.py <bin-dir>
  bin-dir contains envk, envk-server, envk-source built from this checkout.
"""

import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
REF = ROOT / "docs-site/src/content/docs/reference"

PAGES = {
    "index": REF / "index.mdx",
    "cli": REF / "cli.mdx",
    "core": REF / "core.mdx",
    "server": REF / "server.mdx",
    "source": REF / "source.mdx",
    "desktop": REF / "desktop.mdx",
    "web-ui": REF / "web-ui.mdx",
}

# Where each page's environment names should be defined.
ENV_SOURCES = {
    "index": [
        ROOT / "docs-site/public",
        ROOT / "public/app/client/cli",
        ROOT / "public/app/server",
        ROOT / "public/sdks/envkey-source",
        ROOT / "src-tauri/src",
        ROOT / "deploy/docker",
    ],
    "cli": [ROOT / "public/app/client/cli", ROOT / "docs-site/public"],
    "core": [ROOT / "public/app/client/cli", ROOT / "docs-site/public"],
    "server": [ROOT / "public/app/server", ROOT / "deploy/docker"],
    "source": [
        ROOT / "public/sdks/envkey-source",
        ROOT / "docs-site/public",
    ],
    "desktop": [ROOT / "src-tauri/src"],
    "web-ui": [ROOT / "public/app/client/cli"],
}

ENV_RE = re.compile(
    r"\b(?:"
    r"ENVK_[A-Z0-9_]+|ENVKEY|ENVKEY_[A-Z0-9_]+|CLI_ENVKEY|"
    r"DATABASE_[A-Z0-9_]+|SMTP_[A-Z0-9_]+|"
    r"NODE_ENV|SENDER_EMAIL|COMMUNITY_AUTH_HASH|DEPLOYMENT_TAG|"
    r"EMAIL_TOKEN_EXPIRATION_MS|FAILOVER_SIGNING_PUBKEY|SOCKET_PORT|"
    r"XDG_[A-Z0-9_]+|APPDATA|USERPROFILE|HOME|SHELL|"
    r"DBUS_SESSION_BUS_ADDRESS|SSL_CERT_FILE|SSL_CERT_DIR|"
    r"__ENVKEY_[A-Z0-9_]+|LOG_REQUESTS"
    r")\b"
)

FLAG_RE = re.compile(r"^\s+(?:-[A-Za-z],\s+)?(--[A-Za-z0-9][A-Za-z0-9-]*)\b")
DOC_FLAG_RE = re.compile(r"--[a-z0-9][a-z0-9-]*")

# Hidden flags still documented on purpose (not printed by --help).
HIDDEN_FLAGS = {"--daemon", "--dev", "--resolve-envkey"}
GO_FLAG_RE = re.compile(r"^\s{2}(-[A-Za-z0-9][A-Za-z0-9-]*)\b")


def help_text(binary: Path, args: list[str]) -> str:
    cmd = [str(binary), *args, "--help"]
    try:
        out = subprocess.run(cmd, capture_output=True, text=True, timeout=30)
    except subprocess.TimeoutExpired:
        return ""
    return out.stdout + out.stderr


def local_flags(text: str) -> set[str]:
    """Long flags from a Cobra command, or single-dash flags from Go's flag."""
    flags: set[str] = set()
    section = None
    for line in text.splitlines():
        if line.startswith("Flags:"):
            section = "flags"
            continue
        if line.startswith("Global Flags:") or line.startswith("Available Commands:"):
            section = None
            continue
        if section == "flags":
            m = FLAG_RE.match(line)
            if m:
                flags.add(m.group(1))
        elif section is None and "Usage of " in text:
            m = GO_FLAG_RE.match(line)
            if m:
                flags.add(m.group(1))
    return flags


def subcommands(text: str) -> list[str]:
    cmds: list[str] = []
    section = False
    for line in text.splitlines():
        if line.startswith("Available Commands:"):
            section = True
            continue
        if section and line.startswith("Flags:"):
            break
        if section:
            m = re.match(r"^  (\S+)\s{2,}", line)
            if m and m.group(1) != "help":
                cmds.append(m.group(1))
    return cmds


def require(binary: Path, args: list[str], page: Path, missing: list[str], seen: set[str]) -> set[str]:
    flags = local_flags(help_text(binary, args))
    seen.update(flags)
    text = page.read_text()
    for flag in flags:
        if flag in ("--help", "-h", "--version", "-version"):
            continue
        if flag not in text:
            missing.append(f"{binary.name} {' '.join(args) or '<root>'}: {flag} not in {page.name}")
    return flags


def source_text(paths: list[Path]) -> str:
    chunks: list[str] = []
    skip = {"node_modules", "target", ".git", "dist", "build"}
    for base in paths:
        for path in base.rglob("*"):
            if any(part in skip for part in path.parts):
                continue
            if path.is_file() and path.suffix in {
                ".go", ".rs", ".sh", ".md", ".mdx", ".json",
                ".yaml", ".yml", ".toml", ".conf", ".ts", ".tsx",
            }:
                try:
                    chunks.append(path.read_text(errors="ignore"))
                except OSError:
                    pass
    return "\n".join(chunks)


def main() -> int:
    if len(sys.argv) != 2:
        print("usage: reference_check.py <bin-dir>", file=sys.stderr)
        return 2
    bins = Path(sys.argv[1])
    cli = bins / "envk"
    srv = bins / "envk-server"
    src = bins / "envk-source"

    missing: list[str] = []
    seen_flags: set[str] = set(HIDDEN_FLAGS)

    # CLI: every command's local flags.
    def walk_cli(path: list[str]) -> None:
        require(cli, path, PAGES["cli"], missing, seen_flags)
        for sub in subcommands(help_text(cli, path)):
            walk_cli(path + [sub])

    walk_cli([])

    # Core: the core command and the commands that own flags.
    for args in (["core"], ["core", "start"], ["core", "restart"], ["core", "serve"]):
        require(cli, args, PAGES["core"], missing, seen_flags)

    # Server: server and migrate.
    require(srv, [], PAGES["server"], missing, seen_flags)
    require(srv, ["migrate"], PAGES["server"], missing, seen_flags)

    # Source.
    require(src, [], PAGES["source"], missing, seen_flags)

    # Reverse flag check: every flag mentioned on a page must be a real flag.
    for name, page in PAGES.items():
        for flag in sorted(set(DOC_FLAG_RE.findall(page.read_text()))):
            if flag not in seen_flags:
                missing.append(f"{page.name}: flag {flag} is not printed by any component help")

    # Environment names: page -> source tree.
    for name, page in PAGES.items():
        text = page.read_text()
        page_envs = set(ENV_RE.findall(text))
        if not page_envs:
            continue
        haystack = source_text(ENV_SOURCES[name])
        for env in sorted(page_envs):
            if env.endswith("_"):
                continue  # wildcard prefix like ENVK_CORE_PROC_*
            if env not in haystack:
                missing.append(f"{page.name}: env {env} not found in its source tree")

    if missing:
        print("reference_check: configuration reference is out of date:", file=sys.stderr)
        for item in missing:
            print(f"  - {item}", file=sys.stderr)
        print("Update docs-site/src/content/docs/reference/ or the component source.", file=sys.stderr)
        return 1

    print(f"reference_check: OK ({len(PAGES)} pages, flags and env names match the source)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
