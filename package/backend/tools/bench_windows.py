"""Measure a fresh Prism process on a disposable 100k-file gallery (Windows)."""
import argparse
import io
import json
import os
from pathlib import Path
import shutil
import socket
import statistics
import subprocess
import tempfile
import time
import urllib.error
import urllib.request

import psutil
from PIL import Image


def images():
    samples = []
    for i in range(24):
        w, h = (2000, 1000) if i % 2 == 0 else (3200, 2500)
        # Different pixels in every image prevent content-hash/preview reuse.
        pattern = Image.linear_gradient("L").rotate(i * 15)
        rgb = Image.merge("RGB", (pattern, pattern.transpose(Image.Transpose.ROTATE_90), Image.new("L", pattern.size, i * 10)))
        out = io.BytesIO()
        rgb.resize((w, h)).save(out, format="JPEG", quality=85)
        samples.append(out.getvalue())
    return samples


def measure(binary, gallery, home):
    samples = images()
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    url = f"http://127.0.0.1:{port}"
    (home / "config.toml").write_text(
        f"[library]\npath = {json.dumps(str(gallery), ensure_ascii=False)}\n"
        f"[server]\nport = {port}\nopen_browser = false\n"
        "[performance]\nparallelism = 4\n[setup]\ndone = true\n",
        encoding="utf-8",
    )
    env = dict(os.environ, GOMAXPROCS="4")
    start = time.perf_counter()
    output = (home / "benchmark.log").open("wb")
    proc = subprocess.Popen([str(binary), "--no_tui", "--home", str(home)], env=env,
                            stdin=subprocess.PIPE, stdout=output, stderr=subprocess.STDOUT)
    http = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def request(path, data=None, method="GET", timeout=30):
        body = data
        content_type = "application/octet-stream"
        if data is not None and not isinstance(data, bytes):
            body = json.dumps(data).encode()
            content_type = "application/json"
        req = urllib.request.Request(url + path, data=body, method=method, headers={"Content-Type": content_type})
        with http.open(req, timeout=timeout) as response:
            raw = response.read()
            return json.loads(raw) if raw else None

    def timed(label, f, count):
        times = []
        for i in range(count):
            t = time.perf_counter()
            f(i)
            times.append((time.perf_counter() - t) * 1000)
        print(f"{label}: first {times[0]:.2f} ms; mean {statistics.mean(times):.2f} ms ({count} calls)", flush=True)

    try:
        # Poll TCP directly: WinSock may wait a second before refusing a connection.
        while True:
            if proc.poll() is not None or time.perf_counter() - start > 60:
                tail = (home / "benchmark.log").read_text(errors="replace")[-4000:]
                raise RuntimeError(f"Prism did not start on {url}\n{tail}")
            try:
                with socket.create_connection(("127.0.0.1", port), timeout=.02):
                    info = request("/api/info")
                if Path(info["library"]["path"]) != gallery or not info["library"]["available"]:
                    raise RuntimeError(f"unexpected gallery: {info['library']}")
                break
            except (OSError, urllib.error.URLError):
                time.sleep(.005)
        print(f"start to /api/info: {time.perf_counter() - start:.3f} s", flush=True)
        # Wait until background recovery and initial file scans have settled.
        process = psutil.Process(proc.pid)
        for _ in range(60):
            if process.cpu_percent(interval=1) < 5:
                break
        print(f"idle working set: {process.memory_info().rss / 2**20:.1f} MiB", flush=True)
        timed("home", lambda _: request("/api/home"), 5)
        timed("file detail", lambda _: request("/api/files/f_000001"), 5)
        timed("file edit", lambda i: request("/api/files/f_000001", {"note": f"performance {i}"}, "PATCH"), 5)
        timed("scope", lambda _: request("/api/stats/scope"), 5)
        request("/api/settings", {"indexing": {"upload": {"on": False}}}, "PATCH")
        group = request("/api/groups", {"name": "Ingest benchmark"}, "POST")["id"]
        manifest = [{"name": f"upload_{i}.jpg", "size": len(data), "type": "image/jpeg"}
                    for i, data in enumerate(samples)]
        start = time.perf_counter()
        task = request(f"/api/groups/{group}/uploads", {"files": manifest}, "POST")
        if len(task["accepted"]) != len(samples):
            raise RuntimeError("incomplete upload manifest")
        for item in task["accepted"]:
            request(f"/api/uploads/{task['taskId']}/{item['slot']}", samples[item["index"]], "PUT")
        while time.perf_counter() - start < 180:
            record = next(t for t in request("/api/tasks") if t["id"] == task["taskId"])
            if record["state"] in ("failed", "canceled"):
                raise RuntimeError(record)
            if record["state"] == "done":
                if record["result"]["added"] != len(samples):
                    raise RuntimeError(record["result"])
                print(f"ingest: {len(samples)/(time.perf_counter()-start):.2f} images/s ({len(samples)} images)", flush=True)
                break
            time.sleep(.01)
        else:
            raise RuntimeError("upload did not finish")
    finally:
        if proc.poll() is None:
            proc.stdin.write(b"/quit\nyes\n")
            proc.stdin.flush()
            try:
                proc.wait(timeout=30)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()
                raise
        proc.stdin.close()
        output.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("exe", type=Path)
    args = parser.parse_args()
    backend = Path(__file__).resolve().parents[1]
    binary = args.exe.resolve(strict=True)
    with tempfile.TemporaryDirectory(prefix="prism-benchmark-") as scratch:
        home = Path(scratch)
        gallery = home / "gallery"
        subprocess.run(["go", "run", "-tags", "sqlite_fts5", "./tools/synthgallery", "-out", str(gallery)],
                       cwd=backend, env=dict(os.environ, CGO_ENABLED="1", GOEXPERIMENT="jsonv2"), check=True)
        for name in ("dependence", "frontend"):
            source = binary.parent / name
            if source.is_dir():
                shutil.copytree(source, home / name)
        measure(binary, gallery, home)
