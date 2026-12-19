"""Choosing which flows a run (or a listing) covers.

Patterns are regular expressions matched *anywhere* in a flow's name, the way
`go test -run` and `grep` match: `pitch` selects every flow with "pitch" in its
name, `^pitch$` selects exactly one. Several patterns are OR'd together.

The same flags drive `--list` and a real run, so the habit is:

    python noCRUD.py -l -f 'pitch|vote' -x seed     # preview the selection
    python noCRUD.py    -f 'pitch|vote' -x seed     # run exactly that

Keep patterns to the syntax Go's RE2 also accepts (no lookarounds or
backreferences) and a pattern means the same thing in both runners.
"""

import re


class SelectionError(Exception):
    """A pattern didn't compile. Bad input, not a failed flow."""


def compile_patterns(patterns, flag):
    compiled = []
    for p in patterns or []:
        try:
            compiled.append(re.compile(p))
        except re.error as e:
            raise SelectionError(f"{flag} {p!r} is not a valid regular expression: {e}")
    return compiled


def matches_any(name, compiled):
    return any(c.search(name) for c in compiled)


def select(groups, include=None, exclude=None):
    """Filter grouped flows by name.

    groups:  {group_name: {flow_name: fn}} — the pool the scope flags left.
    include: patterns a flow must match one of (none means every flow).
    exclude: patterns that drop a flow even if it matched.

    Returns the same shape, keeping group order and the flows' own order.
    """
    inc = compile_patterns(include, "-f")
    exc = compile_patterns(exclude, "-x")
    out = {}
    for group, flows in groups.items():
        out[group] = {
            name: fn
            for name, fn in flows.items()
            if (not inc or matches_any(name, inc)) and not matches_any(name, exc)
        }
    return out


def count(groups):
    return sum(len(f) for f in groups.values())
