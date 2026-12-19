"""The last request a flow made, kept so a failure can show it.

When a flow fails, the runners put this in its --json entry as
`last_exchange`: usually that's the request that failed, and when the failure
was an assertion instead, it's the last thing the backend said. It's the first
thing you'd want from a CI run you can't easily repeat.

Headers, cookies and bodies are kept exactly as sent, nothing masked (see
utils/verbose.py for why). Each body is capped at MAX_BODY so one large list
response can't swamp the results file. The shape matches the Go runner's
apiclient.Exchange.

State is per process, which is per flow: the parallel runner gives each flow
its own worker call and the serial runner runs one at a time, and both call
reset() as a flow starts.
"""

MAX_BODY = 64 * 1024

_last = None


def reset():
    global _last
    _last = None


def last():
    return _last


def _cap(body) -> str:
    if body is None:
        return ""
    if isinstance(body, bytes):
        raw = body
    else:
        raw = str(body).encode("utf-8")
    if len(raw) <= MAX_BODY:
        return raw.decode("utf-8", errors="replace")
    cut = raw[:MAX_BODY].decode("utf-8", errors="ignore")
    return f"{cut}…[truncated {len(raw) - MAX_BODY} bytes]"


def record(prepared, response=None, elapsed_ms=0.0, error=None):
    """Remember one request (a requests.PreparedRequest) and its response."""
    global _last
    request = {
        "method": prepared.method,
        "url": prepared.url,
        "headers": dict(prepared.headers),
    }
    body = _cap(prepared.body)
    if body:
        request["body"] = body

    entry = {"request": request, "response": None, "ms": round(elapsed_ms, 6)}
    if response is not None:
        resp = {
            "status": response.status_code,
            "reason": response.reason or "",
            "headers": dict(response.headers),
        }
        resp_body = _cap(response.content)
        if resp_body:
            resp["body"] = resp_body
        entry["response"] = resp
    if error is not None:
        entry["error"] = str(error)
    _last = entry
