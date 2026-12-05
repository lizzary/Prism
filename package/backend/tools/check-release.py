"""Exercise the Windows release in a fresh writable installation directory."""
import argparse
import contextlib
import http.cookiejar
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
import zipfile


def client():
    return urllib.request.build_opener(
        urllib.request.ProxyHandler({}),
        urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()),
    )


def request(browser, url, method="GET", data=None, status=200):
    body = None if data is None else json.dumps(data).encode()
    req = urllib.request.Request(url, data=body, method=method,
                                 headers={"Content-Type": "application/json"})
    try:
        response = browser.open(req, timeout=3)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        if response.status != status:
            raise RuntimeError(f"{method} {req.selector}: expected {status}, got {response.status}")
        if response.headers.get_content_type() == "application/json":
            return json.load(response)
        return response.read()


def command(proc, text):
    proc.stdin.write((text + "\n").encode())
    proc.stdin.flush()


def await_state(browser, base, condition):
    deadline = time.monotonic() + 5
    while time.monotonic() < deadline:
        state = request(browser, base + "/api/access")
        if condition(state):
            return
        time.sleep(0.05)
    raise RuntimeError("Terminal command did not update the access state")


@contextlib.contextmanager
def server(root, base):
    env = dict(os.environ)
    env.pop("PRISM_HOME", None)
    env["PATH"] = str(Path(os.environ["SystemRoot"]) / "System32")
    with tempfile.TemporaryFile() as log:
        proc = subprocess.Popen([root / "prism.exe", "--no_tui"], cwd=root.parent,
                                stdin=subprocess.PIPE, stdout=log, stderr=log, env=env,
                                creationflags=subprocess.CREATE_NO_WINDOW)
        try:
            browser = client()
            deadline = time.monotonic() + 20
            while proc.poll() is None and time.monotonic() < deadline:
                try:
                    request(browser, base + "/api/access")
                    break
                except urllib.error.URLError:
                    time.sleep(0.05)
            else:
                log.seek(0)
                raise RuntimeError(log.read().decode("utf8", "replace"))
            yield browser, proc
        finally:
            if proc.poll() is None:
                proc.stdin.write(b"/quit\nyes\n")
                proc.stdin.flush()
                try:
                    proc.wait(15)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()
                    raise
            proc.stdin.close()
            if proc.returncode:
                raise RuntimeError(f"Prism exited with status {proc.returncode}")


def check_guest(addresses, password):
    # Pass the ephemeral password through stdin, and keep the guest filesystem untouched.
    for addr in addresses:
        base = addr["url"]
        args = ["wsl.exe", "--exec", "curl", "--noproxy", "*", "--silent", "--fail",
                "--max-time", "4", "--header", "Content-Type: application/json",
                "--write-out", "%{http_code}", "--data-binary", "@-", base + "/api/session"]
        reply = subprocess.run(args, input=json.dumps({"password": password}).encode(),
                               capture_output=True, timeout=15)
        if reply.returncode == 0 and reply.stdout == b"204":
            print(f"WSL guest logged in via the advertised {addr['name']} address.")
            return
    raise RuntimeError("The WSL guest could not log in through any advertised LAN address.")


def check_hosted(browser, base, frontend):
    assert b"<html" in request(browser, base + "/")
    checked = 0
    for file in frontend.rglob("*"):
        if not file.is_file():
            continue
        path = file.relative_to(frontend).as_posix()
        url = "/" if path == "index.html" else "/" + urllib.parse.quote(path)
        with browser.open(base + url, timeout=5) as response:
            assert response.read() == file.read_bytes(), path
            cache = response.headers.get("Cache-Control", "")
            if path == "index.html":
                assert "no-store" in cache, path
            elif path.startswith("fonts/"):
                assert "immutable" not in cache, path
        checked += 1
    request(browser, base + "/absent-resource.js", status=404)
    print(f"Hosted {checked} installed files byte-for-byte.")


def check_api_only(root, base):
    # Only change the extracted copy in this check's temporary directory.
    frontend = root / "frontend"
    frontend.rename(root / "saved-frontend")
    for case in ("missing frontend", "missing index", "unreadable index"):
        if case == "missing index":
            frontend.mkdir()
        elif case == "unreadable index":
            (frontend / "index.html").mkdir()
        with server(root, base) as (browser, _):
            assert b"API-only" in request(browser, base + "/"), case
            info = request(browser, base + "/api/info")
            assert not info["frontend"] and info["library"]["available"], case
            request(browser, base + "/api/access")
            request(browser, base + "/absent-resource.js", status=404)
        print(f"API-only fallback passed with {case}.")


def check(archive, version, lan, wsl):
    with tempfile.TemporaryDirectory(prefix="prism-release-") as temp:
        root = Path(temp) / "Prism"
        with zipfile.ZipFile(archive) as bundle:
            if any(name.replace("\\", "/").startswith("frontend/mock/") for name in bundle.namelist()):
                raise RuntimeError("Release contains the retired sample gallery. Rebuild the frontend and package it again.")
            bundle.extractall(root)
        for name in ("data", "logs", "config.toml"):
            if (root / name).exists():
                raise RuntimeError(f"Found machine-specific content in the archive: {name}")
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        # Disable automatic browser launch on the test host.
        (root / "config.toml").write_text(f"[server]\nport={port}\nopen_browser=false\n", encoding="utf8")
        base = f"http://127.0.0.1:{port}"
        password = secrets.token_urlsafe(32)
        with server(root, base) as (browser, _):
            info = request(browser, base + "/api/info")
            assert info["version"] == version and info["library"]["available"] and info["frontend"], info
            assert all(d["available"] for d in info["dependencies"]), info["dependencies"]
            check_hosted(browser, base, root / "frontend")
            assert request(browser, base + "/api/access")["firstRun"]
            request(browser, base + "/api/setup", "POST", {"password": password, "server": lan, "mcp": True}, 204)
            request(client(), base + "/api/info", status=401)
            saved = request(browser, base + "/api/access")
            assert saved["server"]["enabled"] == lan and not saved["server"]["running"]
            print("Fresh release:", [(d["name"], d["version"]) for d in info["dependencies"]])
        with server(root, base) as (browser, proc):
            assert request(browser, base + "/api/access")["locked"]
            request(browser, base + "/api/session", "POST", {"password": password}, 204)
            state = request(browser, base + "/api/access")
            assert not state["firstRun"] and state["server"]["running"] == lan and state["mcp"]["enabled"]
            if lan:
                addresses = state["server"]["addresses"]
                assert addresses, "No non-loopback IPv4 interface available"
                for addr in addresses:
                    assert request(client(), addr["url"] + "/api/access")["locked"]
                print(f"Reached the restarted listener via {len(addresses)} local interface address(es).")
                if wsl:
                    check_guest(addresses, password)
            command(proc, "/mcp off")
            await_state(browser, base, lambda state: not state["mcp"]["enabled"])
            request(browser, base + "/mcp", status=404)
            command(proc, "/lan off")
            await_state(browser, base, lambda state: not state["server"]["enabled"])
        with server(root, base) as (browser, proc):
            assert request(browser, base + "/api/access")["locked"]
            command(proc, "/reset_pwd\nyes")
            await_state(browser, base, lambda state: not state["locked"] and not state["password"]["enabled"])
            request(browser, base + "/api/info")
            print("Terminal commands /mcp, /lan and /reset_pwd passed.")
        assert (root / "data/prism.db").is_file() and list((root / "logs").glob("*.log"))
        check_api_only(root, base)


if __name__ == "__main__":
    args = argparse.ArgumentParser(description=__doc__)
    args.add_argument("archive", type=Path)
    args.add_argument("--version", default=(Path(__file__).resolve().parents[1] / "VERSION").read_text().strip())
    args.add_argument("--lan", action="store_true", help="also test the password-protected LAN listener after restart")
    args.add_argument("--wsl", action="store_true", help="also log in over LAN from the default WSL guest with curl")
    options = args.parse_args()
    check(options.archive, options.version, options.lan or options.wsl, options.wsl)
