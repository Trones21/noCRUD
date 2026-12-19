"""Showing exactly what went over the wire.

    -v    every request: method, URL, headers (cookies included), body
    -vv   ...and every response: status, headers, body

Nothing is masked. noCRUD points at dev and test backends, and a wrong CSRF
header or a stale session cookie is often the very thing you're debugging, so
you need to see the value that was actually sent.

The level travels in NOCRUD_VERBOSE so that parallel workers (separate
processes) inherit it, the same way --perf does. You can also set it yourself
without the flag.
"""

import os

INDENT = "    "


def level() -> int:
    try:
        return int(os.getenv("NOCRUD_VERBOSE", "0") or 0)
    except ValueError:
        return 0


def _body_text(body) -> str:
    if body is None:
        return ""
    if isinstance(body, bytes):
        try:
            return body.decode("utf-8")
        except UnicodeDecodeError:
            return f"<{len(body)} bytes of binary>"
    return str(body)


def _print_headers(headers):
    for k, v in headers.items():
        print(f"{INDENT}{k}: {v}")


def print_request(prepared):
    """A requests.PreparedRequest, after the session merged in its headers and cookies."""
    if level() < 1:
        return
    print(f"→ {prepared.method} {prepared.url}")
    _print_headers(prepared.headers)
    body = _body_text(prepared.body)
    if body:
        print(f"{INDENT}{body}")


def print_response(response, elapsed_ms):
    if level() < 2:
        return
    print(f"← {response.status_code} {response.reason} ({elapsed_ms:.2f} ms)")
    _print_headers(response.headers)
    if response.text:
        print(f"{INDENT}{response.text}")
    print()
