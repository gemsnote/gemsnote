#!/usr/bin/env python3
"""Check docs/development/API2_OPENAPI.yaml against conf/routes.

New API2 routes must be added to the merged contract by hand; this script
reports drift in both directions so the spec never silently lags behind.

Usage: python3 scripts/check-api2-openapi.py
Exit code 1 when the two disagree.
"""
import re
import sys
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parent.parent
SPEC = ROOT / "docs" / "development" / "API2_OPENAPI.yaml"
ROUTES = ROOT / "conf" / "routes"


def normalize(path: str) -> str:
    path = path[len("/api2"):] or "/"
    path = re.sub(r":pathMatch\(\.\*\)\*", "{path}", path)
    return re.sub(r":([A-Za-z_][A-Za-z0-9_]*)", r"{\1}", path)


def declared() -> dict[str, set[str]]:
    result: dict[str, set[str]] = {}
    for line in ROUTES.read_text().splitlines():
        match = re.match(r"^(GET|POST|PUT|PATCH|DELETE)\s+(/api2/\S+)\s+(\S+)", line.strip())
        if not match:
            continue
        method, path, _ = match.groups()
        result.setdefault(normalize(path), set()).add(method.lower())
    return result


def documented() -> dict[str, set[str]]:
    spec = yaml.safe_load(SPEC.read_text())
    return {path: {method for method in methods if method in
                   {"get", "post", "put", "patch", "delete"}}
            for path, methods in spec["paths"].items()}


def main() -> int:
    routes, spec = declared(), documented()
    missing = [(p, sorted(m)) for p, m in routes.items() if p not in spec]
    extra = [(p, sorted(m)) for p, m in spec.items() if p not in routes]
    partial = [(p, sorted(routes[p] - spec.get(p, set()))) for p in routes if p in spec and routes[p] - spec.get(p, set())]
    for label, items in (("missing from spec", missing), ("not in conf/routes", extra), ("method missing", partial)):
        for path, methods in items:
            print(f"{label}: {','.join(methods).upper()} {path}")
    if missing or extra or partial:
        return 1
    print(f"API2 OpenAPI matches conf/routes ({len(routes)} paths)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
