#!/usr/bin/env python3
"""Render the conformance templates with Jinja2 3.1.2 and DocForge's filters.

The Go engine in internal/tmpl must print exactly what Jinja2 prints for every
template in cases/ (PRD 12.8, MOD-TPL-01). This script makes the expected files:

  PYTHONPATH=/path/to/jinja2-3.1.2 python3 render.py /path/to/docforge/engine/filters.py

Run it from any folder. It refuses any Jinja2 other than 3.1.2. The environment
is DocForge's (engine/renderer.py): StrictUndefined, keep_trailing_newline,
trim_blocks and lstrip_blocks, with every filter in DocForge's ALL_FILTERS.

For cases/NAME.j2 it reads cases/NAME.json, or context.json when there is none,
and writes expected/NAME.out with the rendered text, or expected/NAME.err with
the exception's class name when Jinja2 refuses the template or stops rendering.
expected/ENGINE.txt records the Jinja2 version and the SHA-256 of filters.py.
The templates and data are synthetic; no DocForge template text is used.
"""

import hashlib
import importlib.util
import json
import os
import sys


def main() -> int:
    if len(sys.argv) != 2:
        print(__doc__, file=sys.stderr)
        return 2
    filters_path = sys.argv[1]

    import jinja2
    from jinja2 import Environment, StrictUndefined

    if jinja2.__version__ != "3.1.2":
        print(f"need Jinja2 3.1.2, found {jinja2.__version__}", file=sys.stderr)
        return 1

    spec = importlib.util.spec_from_file_location("docforge_filters", filters_path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)

    env = Environment(
        undefined=StrictUndefined,
        keep_trailing_newline=True,
        trim_blocks=True,
        lstrip_blocks=True,
    )
    for name, func in module.ALL_FILTERS.items():
        env.filters[name] = func

    here = os.path.dirname(os.path.abspath(__file__))
    cases = os.path.join(here, "cases")
    expected = os.path.join(here, "expected")
    with open(os.path.join(here, "context.json"), encoding="utf-8") as f:
        shared = json.load(f)

    for old in os.listdir(expected):
        if old.endswith((".out", ".err")):
            os.remove(os.path.join(expected, old))

    count = 0
    for entry in sorted(os.listdir(cases)):
        if not entry.endswith(".j2"):
            continue
        name = entry[:-3]
        with open(os.path.join(cases, entry), encoding="utf-8", newline="") as f:
            source = f.read()
        ctx_path = os.path.join(cases, name + ".json")
        context = shared
        if os.path.exists(ctx_path):
            with open(ctx_path, encoding="utf-8") as f:
                context = json.load(f)
        try:
            out = env.from_string(source).render(**context)
        except Exception as e:  # noqa: BLE001 - the class name is the expectation
            with open(os.path.join(expected, name + ".err"), "w", encoding="utf-8", newline="") as f:
                f.write(type(e).__name__ + "\n")
        else:
            with open(os.path.join(expected, name + ".out"), "w", encoding="utf-8", newline="") as f:
                f.write(out)
        count += 1

    with open(filters_path, "rb") as f:
        digest = hashlib.sha256(f.read()).hexdigest()
    with open(os.path.join(expected, "ENGINE.txt"), "w", encoding="utf-8", newline="") as f:
        f.write(f"jinja2 {jinja2.__version__}\nfilters.py sha256 {digest}\ncases {count}\n")
    print(f"rendered {count} cases")
    return 0


if __name__ == "__main__":
    sys.exit(main())
